// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

// PendingLifetime is how long a pending login lives after its password step.
// A wrong second step keeps the original expiry, so retries never extend it.
const PendingLifetime = 5 * time.Minute

// PendingAttempts is how many second steps one password step allows.
const PendingAttempts = 5

// pendingTokenBytes is the length of a pending login token before encoding.
const pendingTokenBytes = 32

// pendingTokenLen is the length of a token in unpadded base64url.
var pendingTokenLen = base64.RawURLEncoding.EncodedLen(pendingTokenBytes)

// pendingHashDomain keys the fingerprint of the stored password hash in a
// pending login. It is a domain separator, not a secret: the fingerprint only
// binds the record to the hash, and the hash itself is never a password.
const pendingHashDomain = "govue/account/pending-hash/v1"

// passwordHashSum is the fingerprint [PendingLogin.PasswordHashSum] holds for
// the stored password hash.
func passwordHashSum(hash string) [sha256.Size]byte {
	m := hmac.New(sha256.New, []byte(pendingHashDomain))
	m.Write([]byte(hash))

	var sum [sha256.Size]byte
	copy(sum[:], m.Sum(nil))

	return sum
}

// PendingLogin is a half authenticated login as the [PendingStore] holds it:
// the password step passed, and a second step has not yet finished it. It is
// no session and grants nothing on its own.
type PendingLogin struct {
	// AccountID is the id of the account whose password was proved. A second
	// step refuses an account found under Login with another id.
	AccountID string

	// Login is the login the password step found the account under. A second
	// step reads the account again through [Store.FindByLogin] with it.
	Login string

	// PasswordHashSum is a fingerprint of the password hash the store held
	// when the password step ended: an HMAC-SHA-256 of the stored hash under a
	// fixed domain separator. A second step refuses the record when the
	// stored hash no longer has this fingerprint, so a password change between
	// the two steps ends the pending login. A store keeps it as opaque bytes.
	PasswordHashSum [sha256.Size]byte

	// AttemptsLeft is how many second steps may still be tried. A wrong one
	// puts the record back with one fewer, and at zero the login ends.
	AttemptsLeft int

	// ExpiresAt is when the pending login stops being usable.
	ExpiresAt time.Time
}

// PendingStore keeps pending logins between the password step and the second
// step. Every record is single use: Take returns it and deletes it in one
// step, so a replayed cookie finds nothing.
//
// The key is the hex SHA-256 of the token the browser holds in its cookie. The
// store never sees the token itself, so a dump of the store yields no usable
// cookie. A key is never reused.
//
// A product with several replicas needs a store they share, or a second step
// may land on a replica that never saw the password step. Such a store keeps
// Take atomic across replicas: a read followed by a delete lets two second
// steps with one token both pass. RunPending of the accounttest package is
// the conformance suite every such store runs.
//
// An implementation is safe for concurrent use.
type PendingStore interface {
	// Put stores p under key.
	Put(ctx context.Context, key string, p PendingLogin) error

	// Take returns the record stored under key and deletes it, in one step.
	// A missing key, a key taken before and an expired record return
	// [ErrNotFound].
	Take(ctx context.Context, key string) (PendingLogin, error)
}

// DefaultMaxPending bounds a [MemoryPendingStore] when
// [MemoryPendingConfig.MaxEntries] is zero.
const DefaultMaxPending = 10000

// MemoryPendingConfig configures a [MemoryPendingStore].
type MemoryPendingConfig struct {
	// MaxEntries bounds how many pending logins are held. When it is reached,
	// expired records are dropped first, then the oldest live one. Zero is
	// [DefaultMaxPending].
	MaxEntries int

	// Now is the clock. Nil is time.Now.
	Now func() time.Time
}

// MemoryPendingStore is the default [PendingStore]: a map in memory, bounded,
// for one process. An application with several replicas behind a load
// balancer without sticky sessions needs a shared store instead.
//
// When it is full it drops the oldest record, so a flood of password steps
// cannot fill memory. The cost is that whoever holds the password of an
// account of their own can push out another person's pending login, and that
// person starts again. The password step needs a per client rate limit for
// that reason. Refusing new records when full would let the same flood stop
// every login for a whole lifetime instead.
type MemoryPendingStore struct {
	max int
	now func() time.Time

	mu sync.Mutex
	// head and tail are the oldest and the newest entry, a doubly linked list
	// in the order the records were put.
	head, tail *memoryPending
	byKey      map[string]*memoryPending
}

type memoryPending struct {
	key        string
	pending    PendingLogin
	prev, next *memoryPending
}

var _ PendingStore = (*MemoryPendingStore)(nil)

// NewMemoryPendingStore returns an empty store. A negative MaxEntries is an
// error.
func NewMemoryPendingStore(cfg MemoryPendingConfig) (*MemoryPendingStore, error) {
	if cfg.MaxEntries < 0 {
		return nil, fmt.Errorf("account: memory pending store: max entries %d is negative", cfg.MaxEntries)
	}
	if cfg.MaxEntries == 0 {
		cfg.MaxEntries = DefaultMaxPending
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	return &MemoryPendingStore{
		max:   cfg.MaxEntries,
		now:   cfg.Now,
		byKey: map[string]*memoryPending{},
	}, nil
}

// Put stores p under key.
func (s *MemoryPendingStore) Put(_ context.Context, key string, p PendingLogin) error {
	if key == "" {
		return errors.New("account: memory pending store: empty key")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if e, ok := s.byKey[key]; ok {
		s.remove(e)
	}
	s.dropExpired()
	for len(s.byKey) >= s.max {
		s.remove(s.head)
	}

	e := &memoryPending{key: key, pending: p, prev: s.tail}
	if s.tail != nil {
		s.tail.next = e
	} else {
		s.head = e
	}
	s.tail = e
	s.byKey[key] = e

	return nil
}

// Take returns the record under key and deletes it.
func (s *MemoryPendingStore) Take(_ context.Context, key string) (PendingLogin, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	e, ok := s.byKey[key]
	if !ok {
		return PendingLogin{}, ErrNotFound
	}
	s.remove(e)

	if !s.now().Before(e.pending.ExpiresAt) {
		return PendingLogin{}, ErrNotFound
	}

	return e.pending, nil
}

// Len returns how many records are held, expired ones included until the next
// Put drops them. It exists for tests.
func (s *MemoryPendingStore) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.byKey)
}

// dropExpired removes expired records from the front. Records are stored in
// the order they were put. A record put back after a wrong code keeps its
// earlier expiry behind younger ones, and waits until it reaches the front or
// is taken, and Take refuses it then.
func (s *MemoryPendingStore) dropExpired() {
	now := s.now()
	for s.head != nil && !now.Before(s.head.pending.ExpiresAt) {
		s.remove(s.head)
	}
}

// remove unlinks e and forgets its key.
func (s *MemoryPendingStore) remove(e *memoryPending) {
	if e.prev != nil {
		e.prev.next = e.next
	} else {
		s.head = e.next
	}
	if e.next != nil {
		e.next.prev = e.prev
	} else {
		s.tail = e.prev
	}
	e.prev, e.next = nil, nil
	delete(s.byKey, e.key)
}

// newPendingToken returns a fresh token, 32 random bytes in unpadded
// base64url, and the store key of it. A read error of crypto/rand fails it.
func newPendingToken() (token, key string, err error) {
	raw := make([]byte, pendingTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("account: pending login token: %w", err)
	}

	return base64.RawURLEncoding.EncodeToString(raw), pendingKeyOf(raw), nil
}

// pendingKey returns the store key of token, or false for a value that is not
// exactly one encoded token. It never touches the store.
func pendingKey(token string) (string, bool) {
	if len(token) != pendingTokenLen {
		return "", false
	}

	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != pendingTokenBytes {
		return "", false
	}

	return pendingKeyOf(raw), true
}

// validPendingKey reports whether key has the form of a store key: 64 lower
// case hex digits.
func validPendingKey(key string) bool {
	if len(key) != 2*sha256.Size {
		return false
	}
	for _, c := range []byte(key) {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}

	return true
}

// pendingKeyOf is the hex SHA-256 of the raw token bytes.
func pendingKeyOf(raw []byte) string {
	sum := sha256.Sum256(raw)

	return hex.EncodeToString(sum[:])
}
