// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package accounttest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
)

// PendingHarness describes the [account.PendingStore] under test.
type PendingHarness struct {
	// NewStore returns the store a check runs against. It may return a fresh
	// store or the same one every time: every check uses random keys of its
	// own. Required.
	NewStore func(t *testing.T) account.PendingStore

	// Racers and Rounds tune the concurrency check as [Harness.Racers] and
	// [Harness.Rounds] do for [Run], with the same defaults and limits.
	Racers int
	Rounds int
}

// RunPending checks the store h describes against the account.PendingStore
// contract, each guard as its own subtest: a record comes back as it was put,
// Take hands it out once, also to racing calls, an expired record is never
// handed out, and keys stay apart. A store that fails one of them lets a
// pending login be used twice or after its end, which undoes the attempt
// limit of the second step.
//
// The expiry check puts a record that ended a minute before the wall clock,
// so the store compares against the real time. The concurrency check has the
// limits the package doc describes for [Run].
func RunPending(t *testing.T, h PendingHarness) {
	t.Helper()

	if h.NewStore == nil {
		t.Fatal("accounttest: PendingHarness.NewStore is required")
	}
	if h.Racers < 0 || h.Racers == 1 || h.Rounds < 0 {
		t.Fatalf("accounttest: PendingHarness.Racers %d and PendingHarness.Rounds %d: want zero for the default, at least two racers and a positive number of rounds", h.Racers, h.Rounds)
	}

	checks := []struct {
		name string
		run  func(*testing.T, PendingHarness)
	}{
		{"Take/ReturnsFieldsAsGiven", checkPendingFields},
		{"Take/Once", checkPendingOnce},
		{"Take/UnknownKey", checkPendingUnknown},
		{"Take/Expired", checkPendingExpired},
		{"Take/KeysStayApart", checkPendingKeysApart},
		{"Take/ConcurrentOnce", checkPendingConcurrentOnce},
	}

	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			c.run(t, h)
		})
	}
}

// pendingKey returns a key of the shape the account package uses, the hex
// SHA-256 of 32 random bytes.
func pendingKey(t *testing.T) string {
	t.Helper()

	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatalf("read random key: %v", err)
	}
	sum := sha256.Sum256(raw[:])

	return hex.EncodeToString(sum[:])
}

// livePending returns a record with fake values that is valid for a while.
func livePending(t *testing.T) account.PendingLogin {
	t.Helper()

	// The fingerprint is opaque to a store, so random bytes stand in for it.
	var sum [sha256.Size]byte
	if _, err := rand.Read(sum[:]); err != nil {
		t.Fatalf("read random fingerprint: %v", err)
	}

	return account.PendingLogin{
		AccountID:       "fake-account-" + pendingKey(t)[:8],
		Login:           uniqueLogin(t, "pending"),
		PasswordHashSum: sum,
		AttemptsLeft:    account.PendingAttempts - 2,
		// Whole seconds in UTC, so a store that keeps a timestamp to the
		// microsecond gives back an equal time.
		ExpiresAt: time.Now().Add(account.PendingLifetime).Truncate(time.Second).UTC(),
	}
}

// put stores p under key and fails t on error.
func put(t *testing.T, store account.PendingStore, key string, p account.PendingLogin) {
	t.Helper()

	if err := store.Put(t.Context(), key, p); err != nil {
		t.Fatalf("Put: %v", err)
	}
}

// samePending reports whether got carries the fields of want.
func samePending(got, want account.PendingLogin) bool {
	return got.AccountID == want.AccountID &&
		got.Login == want.Login &&
		got.PasswordHashSum == want.PasswordHashSum &&
		got.AttemptsLeft == want.AttemptsLeft &&
		got.ExpiresAt.Equal(want.ExpiresAt)
}

func checkPendingFields(t *testing.T, h PendingHarness) {
	store := h.NewStore(t)
	key, want := pendingKey(t), livePending(t)
	put(t, store, key, want)

	got, err := store.Take(t.Context(), key)
	if err != nil {
		t.Fatalf("Take: %v", err)
	}
	if !samePending(got, want) {
		t.Errorf("Take = %+v, want %+v, the record as it was put", got, want)
	}
}

func checkPendingOnce(t *testing.T, h PendingHarness) {
	store := h.NewStore(t)
	key := pendingKey(t)
	put(t, store, key, livePending(t))

	if _, err := store.Take(t.Context(), key); err != nil {
		t.Fatalf("first Take: %v", err)
	}

	_, err := store.Take(t.Context(), key)
	wantNotFound(t, "second Take of one key", err)
}

func checkPendingUnknown(t *testing.T, h PendingHarness) {
	store := h.NewStore(t)

	_, err := store.Take(t.Context(), pendingKey(t))
	wantNotFound(t, "Take of a key never put", err)
}

func checkPendingExpired(t *testing.T, h PendingHarness) {
	store := h.NewStore(t)
	key, p := pendingKey(t), livePending(t)
	p.ExpiresAt = time.Now().Add(-time.Minute).Truncate(time.Second).UTC()
	put(t, store, key, p)

	_, err := store.Take(t.Context(), key)
	wantNotFound(t, "Take of an expired record", err)
}

func checkPendingKeysApart(t *testing.T, h PendingHarness) {
	store := h.NewStore(t)
	first, second := pendingKey(t), pendingKey(t)
	a, b := livePending(t), livePending(t)
	put(t, store, first, a)
	put(t, store, second, b)

	got, err := store.Take(t.Context(), second)
	if err != nil || !samePending(got, b) {
		t.Fatalf("Take(second) = %+v, %v, want %+v", got, err, b)
	}

	got, err = store.Take(t.Context(), first)
	if err != nil || !samePending(got, a) {
		t.Errorf("Take(first) after Take(second) = %+v, %v, want %+v, untouched", got, err, a)
	}
}

func checkPendingConcurrentOnce(t *testing.T, h PendingHarness) {
	store := h.NewStore(t)
	race(t, Harness{Racers: h.Racers, Rounds: h.Rounds},
		func(int) string {
			key := pendingKey(t)
			put(t, store, key, livePending(t))

			return key
		},
		func(ctx context.Context, key string, _ int) error {
			_, err := store.Take(ctx, key)

			return err
		},
		func(round int, _ string, errs []error) {
			if ok, _ := countOutcomes(t, errs, account.ErrNotFound); ok != 1 {
				t.Errorf("round %d: %d racing Takes of one key got the record, want exactly 1", round, ok)
			}
		})
}
