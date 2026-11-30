// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// Fake values only. None of them is anybody's account or login.
var (
	memNow = time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)

	hashA = TokenHash{1}
	hashB = TokenHash{2}
	hashC = TokenHash{3}
)

func memChange(account string, expires time.Time) Change {
	return Change{
		AccountID: account,
		OldLogin:  account + "@example.com",
		NewLogin:  "new-" + account + "@example.com",
		Expires:   expires,
	}
}

func TestMemoryStoreTake(t *testing.T) {
	t.Parallel()

	expires := memNow.Add(time.Hour)

	tests := []struct {
		name string
		at   time.Time
		hash TokenHash
		want error
	}{
		{name: "live record", at: memNow, hash: hashA},
		{name: "last instant before expiry", at: expires.Add(-time.Nanosecond), hash: hashA},
		{name: "at expiry", at: expires, hash: hashA, want: ErrNotFound},
		{name: "after expiry", at: expires.Add(time.Minute), hash: hashA, want: ErrNotFound},
		{name: "unknown hash", at: memNow, hash: hashB, want: ErrNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := NewMemoryStore(0)
			put := memChange("acct-1", expires)
			if err := s.Put(t.Context(), hashA, put); err != nil {
				t.Fatalf("Put: %v", err)
			}

			got, err := s.Take(t.Context(), tt.hash, tt.at)
			if !errors.Is(err, tt.want) {
				t.Fatalf("Take error = %v, want %v", err, tt.want)
			}
			if tt.want == nil && got != put {
				t.Errorf("Take = %+v, want %+v", got, put)
			}

			// A token works once, and an expired one is gone with the first look.
			if tt.hash == hashA {
				if _, err := s.Take(t.Context(), hashA, memNow); !errors.Is(err, ErrNotFound) {
					t.Errorf("second Take error = %v, want ErrNotFound", err)
				}
				if s.len() != 0 {
					t.Errorf("store holds %d records after Take, want 0", s.len())
				}
			}
		})
	}
}

func TestMemoryStorePutReplacesTheRecordOfTheAccount(t *testing.T) {
	t.Parallel()

	s := NewMemoryStore(0)
	expires := memNow.Add(time.Hour)

	if err := s.Put(t.Context(), hashA, memChange("acct-1", expires)); err != nil {
		t.Fatalf("Put first: %v", err)
	}
	if err := s.Put(t.Context(), hashB, memChange("acct-2", expires)); err != nil {
		t.Fatalf("Put other account: %v", err)
	}
	newest := memChange("acct-1", expires.Add(time.Minute))
	if err := s.Put(t.Context(), hashC, newest); err != nil {
		t.Fatalf("Put second: %v", err)
	}

	if _, err := s.Take(t.Context(), hashA, memNow); !errors.Is(err, ErrNotFound) {
		t.Errorf("Take of the replaced token error = %v, want ErrNotFound", err)
	}
	if got, err := s.Take(t.Context(), hashC, memNow); err != nil || got != newest {
		t.Errorf("Take of the newest token = %+v, %v, want %+v", got, err, newest)
	}
	if _, err := s.Take(t.Context(), hashB, memNow); err != nil {
		t.Errorf("another account lost its record: %v", err)
	}
}

func TestMemoryStoreDrop(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		drop    string
		wantErr error
	}{
		{name: "the account with a record", drop: "acct-1", wantErr: ErrNotFound},
		{name: "an account without one", drop: "acct-9"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := NewMemoryStore(0)
			if err := s.Put(t.Context(), hashA, memChange("acct-1", memNow.Add(time.Hour))); err != nil {
				t.Fatalf("Put: %v", err)
			}

			if err := s.Drop(t.Context(), tt.drop); err != nil {
				t.Fatalf("Drop: %v", err)
			}

			_, err := s.Take(t.Context(), hashA, memNow)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Take after Drop error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestMemoryStoreIsBounded(t *testing.T) {
	t.Parallel()

	t.Run("refuses a new account when every record is live", func(t *testing.T) {
		t.Parallel()

		s := NewMemoryStore(2)
		s.now = func() time.Time { return memNow }
		expires := memNow.Add(time.Hour)

		if err := s.Put(t.Context(), hashA, memChange("acct-1", expires)); err != nil {
			t.Fatalf("Put 1: %v", err)
		}
		if err := s.Put(t.Context(), hashB, memChange("acct-2", expires)); err != nil {
			t.Fatalf("Put 2: %v", err)
		}
		if err := s.Put(t.Context(), hashC, memChange("acct-3", expires)); !errors.Is(err, errMemoryFull) {
			t.Fatalf("Put 3 error = %v, want the full error", err)
		}
		if s.len() != 2 {
			t.Errorf("store holds %d records, want 2", s.len())
		}
		if _, err := s.Take(t.Context(), hashA, memNow); err != nil {
			t.Errorf("a refused Put dropped a live record: %v", err)
		}
	})

	t.Run("a full store replaces the record of a known account", func(t *testing.T) {
		t.Parallel()

		s := NewMemoryStore(1)
		s.now = func() time.Time { return memNow }
		expires := memNow.Add(time.Hour)

		if err := s.Put(t.Context(), hashA, memChange("acct-1", expires)); err != nil {
			t.Fatalf("Put 1: %v", err)
		}
		if err := s.Put(t.Context(), hashB, memChange("acct-1", expires)); err != nil {
			t.Fatalf("Put replacement: %v", err)
		}
		if _, err := s.Take(t.Context(), hashB, memNow); err != nil {
			t.Errorf("Take of the replacement: %v", err)
		}
	})

	t.Run("a full store makes room by dropping expired records", func(t *testing.T) {
		t.Parallel()

		now := memNow
		s := NewMemoryStore(2)
		s.now = func() time.Time { return now }

		if err := s.Put(t.Context(), hashA, memChange("acct-1", memNow.Add(time.Minute))); err != nil {
			t.Fatalf("Put 1: %v", err)
		}
		if err := s.Put(t.Context(), hashB, memChange("acct-2", memNow.Add(time.Hour))); err != nil {
			t.Fatalf("Put 2: %v", err)
		}

		now = memNow.Add(2 * time.Minute)
		if err := s.Put(t.Context(), hashC, memChange("acct-3", now.Add(time.Hour))); err != nil {
			t.Fatalf("Put 3 after the first expired: %v", err)
		}
		if s.len() != 2 {
			t.Errorf("store holds %d records, want 2", s.len())
		}
		if _, err := s.Take(t.Context(), hashB, now); err != nil {
			t.Errorf("a live record was dropped: %v", err)
		}
	})
}

func TestMemoryStoreRefusesACancelledContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	s := NewMemoryStore(0)
	if err := s.Put(ctx, hashA, memChange("acct-1", memNow.Add(time.Hour))); !errors.Is(err, context.Canceled) {
		t.Errorf("Put error = %v, want context.Canceled", err)
	}
	if _, err := s.Take(ctx, hashA, memNow); !errors.Is(err, context.Canceled) {
		t.Errorf("Take error = %v, want context.Canceled", err)
	}
	if err := s.Drop(ctx, "acct-1"); !errors.Is(err, context.Canceled) {
		t.Errorf("Drop error = %v, want context.Canceled", err)
	}
}

// A token works once, also when several requests present it together.
func TestMemoryStoreTakeIsSingleUseUnderRace(t *testing.T) {
	t.Parallel()

	s := NewMemoryStore(0)
	if err := s.Put(t.Context(), hashA, memChange("acct-1", memNow.Add(time.Hour))); err != nil {
		t.Fatalf("Put: %v", err)
	}

	const callers = 16

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		wins int
	)
	for range callers {
		wg.Go(func() {
			if _, err := s.Take(context.Background(), hashA, memNow); err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		})
	}
	wg.Wait()

	if wins != 1 {
		t.Errorf("%d callers took the token, want exactly 1", wins)
	}
}
