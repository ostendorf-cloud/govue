// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"sort"
	"sync"
	"time"
)

// queuedDeletion is the queue state of one account.
type queuedDeletion struct {
	hash         TokenHash
	due          time.Time
	claimedUntil time.Time
}

// MemoryDeletions is the deletion half of a [Store] in process memory: the
// four methods QueueDeletion, ClearDeletion, ClaimDeletions and DeleteAccount,
// and [MemoryDeletions.Queued] for the site's own lookups. It is the reference
// the conformance suite and the example run, and a test fake for a site's own
// tests. It is not a production store: it keeps nothing across a restart, so a
// queued deletion would be lost with the process, and it is invisible to a
// second process, such as the cron job. A site keeps the queue state in its own
// account table, see the package doc.
//
// It knows no accounts. QueueDeletion accepts any id, and a site's store that
// embeds it checks the account itself. It is safe for concurrent use.
type MemoryDeletions struct {
	remove func(ctx context.Context, id string) error

	mu     sync.Mutex
	byID   map[string]*queuedDeletion
	byHash map[TokenHash]string
}

// NewMemoryDeletions returns an empty queue. remove is what DeleteAccount calls
// to remove the account and its rows from the site's own store. A nil remove
// only forgets the queue state. remove runs under the lock of the queue, so it
// must not call back into the queue.
func NewMemoryDeletions(remove func(ctx context.Context, id string) error) *MemoryDeletions {
	return &MemoryDeletions{
		remove: remove,
		byID:   map[string]*queuedDeletion{},
		byHash: map[TokenHash]string{},
	}
}

// Queued reports whether the account has a queued deletion. A site's lookup of
// "may this account sign in" calls it on every path, see the package doc.
func (m *MemoryDeletions) Queued(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, queued := m.byID[id]

	return queued
}

// QueueDeletion implements [Store]. A repeat keeps the first hash and due time
// and reports queued false with the stored due time.
func (m *MemoryDeletions) QueueDeletion(ctx context.Context, id string, hash TokenHash, due time.Time) (
	queued bool, stored time.Time, err error,
) {
	if err := ctx.Err(); err != nil {
		return false, time.Time{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if q, ok := m.byID[id]; ok {
		return false, q.due, nil
	}

	m.byID[id] = &queuedDeletion{hash: hash, due: due}
	m.byHash[hash] = id

	return true, due, nil
}

// ClearDeletion implements [Store]. A due or past due account is late, and so
// is a claimed one, whatever the clock says: once a job has claimed the account
// it deletes the data, so a revoke never races a claim.
func (m *MemoryDeletions) ClearDeletion(ctx context.Context, hash TokenHash, now time.Time) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	id, ok := m.byHash[hash]
	if !ok {
		return "", ErrNotFound
	}

	if q := m.byID[id]; !now.Before(q.due) || !q.claimedUntil.IsZero() {
		return "", ErrNotFound
	}

	delete(m.byHash, hash)
	delete(m.byID, id)

	return id, nil
}

// ClaimDeletions implements [Store]. The ids come oldest due time first.
func (m *MemoryDeletions) ClaimDeletions(ctx context.Context, now time.Time, limit int, lease time.Duration) (
	[]string, error,
) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	var ids []string

	for id, q := range m.byID {
		if q.due.After(now) || q.claimedUntil.After(now) {
			continue
		}

		ids = append(ids, id)
	}

	sort.Slice(ids, func(i, j int) bool {
		a, b := m.byID[ids[i]], m.byID[ids[j]]
		if !a.due.Equal(b.due) {
			return a.due.Before(b.due)
		}

		return ids[i] < ids[j]
	})

	if limit < 0 {
		limit = 0
	}
	if len(ids) > limit {
		ids = ids[:limit]
	}

	for _, id := range ids {
		m.byID[id].claimedUntil = now.Add(lease)
	}

	return ids, nil
}

// DeleteAccount implements [Store]. It acts only on an account that is queued
// and due, and answers [ErrNotFound] for any other. A failure of the remove
// callback leaves the account queued.
func (m *MemoryDeletions) DeleteAccount(ctx context.Context, id string, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	q, ok := m.byID[id]
	if !ok || q.due.After(now) {
		return ErrNotFound
	}

	if m.remove != nil {
		if err := m.remove(ctx, id); err != nil {
			return err
		}
	}

	delete(m.byHash, q.hash)
	delete(m.byID, id)

	return nil
}
