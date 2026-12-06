// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account_test

import (
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
)

func TestNewMemoryPendingStore(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		max     int
		wantErr bool
	}{
		{"negative max entries", -1, true},
		{"zero is the default", 0, false},
		{"one entry", 1, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store, err := account.NewMemoryPendingStore(account.MemoryPendingConfig{MaxEntries: tt.max})
			if (err != nil) != tt.wantErr {
				t.Fatalf("NewMemoryPendingStore(MaxEntries %d) error = %v, want error %v", tt.max, err, tt.wantErr)
			}
			if err == nil && store == nil {
				t.Fatal("NewMemoryPendingStore returned no store and no error")
			}
		})
	}

	if account.DefaultMaxPending != 10000 {
		t.Errorf("DefaultMaxPending = %d, want 10000", account.DefaultMaxPending)
	}
}

func TestPendingConstants(t *testing.T) {
	t.Parallel()

	if account.PendingLifetime != 5*time.Minute || account.PendingAttempts != 5 {
		t.Errorf("PendingLifetime %v and PendingAttempts %d, want the ADR's 5m and 5", account.PendingLifetime, account.PendingAttempts)
	}
}

// pendingClock is a settable clock for a memory pending store.
type pendingClock struct{ unix atomic.Int64 }

func (c *pendingClock) now() time.Time { return time.Unix(c.unix.Load(), 0) }

func newPendingAt(t *testing.T, max int) (*account.MemoryPendingStore, *pendingClock) {
	t.Helper()

	clock := &pendingClock{}
	clock.unix.Store(testStart.Unix())

	store, err := account.NewMemoryPendingStore(account.MemoryPendingConfig{MaxEntries: max, Now: clock.now})
	if err != nil {
		t.Fatalf("NewMemoryPendingStore: %v", err)
	}

	return store, clock
}

func pendingFor(clock *pendingClock, lifetime time.Duration) account.PendingLogin {
	return account.PendingLogin{AccountID: "fake-id", Login: fakeLogin, AttemptsLeft: 1, ExpiresAt: clock.now().Add(lifetime)}
}

func TestMemoryPendingStore_evictsTheOldestWhenFull(t *testing.T) {
	t.Parallel()

	store, clock := newPendingAt(t, 3)
	for i := range 4 {
		if err := store.Put(t.Context(), "key-"+strconv.Itoa(i), pendingFor(clock, time.Minute)); err != nil {
			t.Fatalf("Put %d: %v", i, err)
		}
	}

	if n := store.Len(); n != 3 {
		t.Errorf("Len = %d, want the bound 3", n)
	}
	if _, err := store.Take(t.Context(), "key-0"); !errors.Is(err, account.ErrNotFound) {
		t.Errorf("Take of the oldest record = %v, want account.ErrNotFound: it was evicted", err)
	}
	for i := 1; i < 4; i++ {
		if _, err := store.Take(t.Context(), "key-"+strconv.Itoa(i)); err != nil {
			t.Errorf("Take(key-%d) = %v, want the record", i, err)
		}
	}
}

func TestMemoryPendingStore_dropsExpiredBeforeEvicting(t *testing.T) {
	t.Parallel()

	store, clock := newPendingAt(t, 2)
	if err := store.Put(t.Context(), "short", pendingFor(clock, time.Second)); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if err := store.Put(t.Context(), "live", pendingFor(clock, time.Hour)); err != nil {
		t.Fatalf("Put: %v", err)
	}

	clock.unix.Add(2)
	if err := store.Put(t.Context(), "new", pendingFor(clock, time.Hour)); err != nil {
		t.Fatalf("Put: %v", err)
	}

	if _, err := store.Take(t.Context(), "live"); err != nil {
		t.Errorf("Take(live) = %v, want it kept: the expired record makes room first", err)
	}
}

func TestMemoryPendingStore_expiry(t *testing.T) {
	t.Parallel()

	store, clock := newPendingAt(t, 0)
	if err := store.Put(t.Context(), "key", pendingFor(clock, time.Minute)); err != nil {
		t.Fatalf("Put: %v", err)
	}

	clock.unix.Add(60)
	if _, err := store.Take(t.Context(), "key"); !errors.Is(err, account.ErrNotFound) {
		t.Errorf("Take at the expiry = %v, want account.ErrNotFound", err)
	}
	if n := store.Len(); n != 0 {
		t.Errorf("Len = %d after taking an expired record, want 0", n)
	}
}

func TestMemoryPendingStore_refusesAnEmptyKey(t *testing.T) {
	t.Parallel()

	store, clock := newPendingAt(t, 0)
	if err := store.Put(t.Context(), "", pendingFor(clock, time.Minute)); err == nil {
		t.Error("Put with an empty key succeeded, want an error")
	}
}
