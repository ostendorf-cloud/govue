// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"errors"
	"sync"
	"time"
)

// defaultMaxPending bounds a [MemoryStore] built with a zero size.
const defaultMaxPending = 100_000

// errMemoryFull is what [MemoryStore.Put] answers when every slot holds a live
// record. The store refuses rather than forget one, as a forgotten record is
// a link that stops working.
var errMemoryFull = errors.New("page: memory store is full")

// MemoryStore is a [PendingStore] in process memory. It is correct for one
// process and loses every record when the process ends. With several replicas
// a confirm that lands on another replica than the request finds nothing, so a
// site with more than one replica implements the interface over its own
// database. It is bounded and safe for concurrent use.
//
// A full store fails the Put of a free address with a 500, while the Drop of a
// taken or own address still answers 202, so at the bound the two differ. A
// production store must not refuse a Put for capacity reasons, unless the
// bound is the same for every address.
type MemoryStore struct {
	// now is the clock of the sweep of expired records. Tests replace it.
	now func() time.Time

	mu        sync.Mutex
	max       int
	byHash    map[TokenHash]Change
	byAccount map[string]TokenHash
}

var _ PendingStore = (*MemoryStore)(nil)

// NewMemoryStore returns an empty store that holds at most maxPending live
// records, one per account. Zero or less means 100000. A full store drops its
// expired records first and then refuses a new account with an error, so the
// mail change answers 500 and sends nothing. It never forgets a live record.
func NewMemoryStore(maxPending int) *MemoryStore {
	if maxPending <= 0 {
		maxPending = defaultMaxPending
	}

	return &MemoryStore{
		now:       time.Now,
		max:       maxPending,
		byHash:    map[TokenHash]Change{},
		byAccount: map[string]TokenHash{},
	}
}

// Put implements [PendingStore].
func (m *MemoryStore) Put(ctx context.Context, hash TokenHash, c Change) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	// A replacement adds no record, so only a new account meets the bound. A
	// refused Put leaves the earlier record of the account in place, and its
	// link keeps working.
	if _, replacing := m.byAccount[c.AccountID]; !replacing && len(m.byHash) >= m.max {
		m.sweep(m.now())
		if len(m.byHash) >= m.max {
			return errMemoryFull
		}
	}

	// The new record replaces the earlier one of its account, so only the
	// newest link works. A hash that is already held, which random tokens never
	// produce, is replaced as well, so no record is left without its index.
	m.removeAccount(c.AccountID)
	m.removeHash(hash)

	m.byHash[hash] = c
	m.byAccount[c.AccountID] = hash

	return nil
}

// Take implements [PendingStore].
func (m *MemoryStore) Take(ctx context.Context, hash TokenHash, now time.Time) (Change, error) {
	if err := ctx.Err(); err != nil {
		return Change{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	c, ok := m.byHash[hash]
	if !ok {
		return Change{}, ErrNotFound
	}

	// An expired record is deleted too: it is of no use to anybody.
	m.removeHash(hash)

	if !now.Before(c.Expires) {
		return Change{}, ErrNotFound
	}

	return c, nil
}

// Drop implements [PendingStore].
func (m *MemoryStore) Drop(ctx context.Context, accountID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.removeAccount(accountID)

	return nil
}

// len returns the number of records.
func (m *MemoryStore) len() int {
	m.mu.Lock()
	defer m.mu.Unlock()

	return len(m.byHash)
}

// removeAccount deletes the record of the account, if any. The caller holds
// the lock.
func (m *MemoryStore) removeAccount(accountID string) {
	if hash, ok := m.byAccount[accountID]; ok {
		delete(m.byHash, hash)
		delete(m.byAccount, accountID)
	}
}

// removeHash deletes the record with this hash, if any. The caller holds the
// lock.
func (m *MemoryStore) removeHash(hash TokenHash) {
	if c, ok := m.byHash[hash]; ok {
		delete(m.byHash, hash)
		delete(m.byAccount, c.AccountID)
	}
}

// sweep deletes every record that expired at or before now. The caller holds
// the lock. It runs only when the store is full, so the cost of the scan is
// paid at the bound and never on the way to it.
func (m *MemoryStore) sweep(now time.Time) {
	for hash, c := range m.byHash {
		if !now.Before(c.Expires) {
			delete(m.byHash, hash)
			delete(m.byAccount, c.AccountID)
		}
	}
}
