// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package accounttest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"strconv"
	"testing"

	"github.com/ostendorf-cloud/govue/account"
)

// RecoveryHarness describes the [account.RecoveryStore] under test.
type RecoveryHarness struct {
	// NewStore returns the store a check runs against. It may return a fresh
	// store or the same one every time: every check uses accounts of its own.
	// Required.
	NewStore func(t *testing.T) account.RecoveryStore

	// NewAccount returns the id of a fresh account the store may hold codes
	// for, for example after creating a row in the accounts table a foreign
	// key points at. Nil is a random id, for a store that needs no account
	// row.
	NewAccount func(t *testing.T, store account.RecoveryStore) string

	// Racers and Rounds tune the concurrency check as [Harness.Racers] and
	// [Harness.Rounds] do for [Run], with the same defaults and limits.
	Racers int
	Rounds int
}

// RunRecovery checks the store h describes against the account.RecoveryStore
// contract, each guard as its own subtest: a code is used once, also by racing
// calls, a replaced set leaves no earlier code behind, codes stay in their
// account, and the count of codes left is right. A store that fails one of
// them lets a recovery code sign in twice or after it was replaced, and so
// bypass the second factor more than once.
//
// The concurrency check has the limits the package doc describes for [Run].
// No check proves that ReplaceRecoveryCodes is one step: a DELETE and an
// INSERT outside one transaction pass every check here, and only a failure
// or a reader between the two would show it, which a suite cannot place on
// purpose. The adapter runs both in one transaction, as the interface says.
func RunRecovery(t *testing.T, h RecoveryHarness) {
	t.Helper()

	if h.NewStore == nil {
		t.Fatal("accounttest: RecoveryHarness.NewStore is required")
	}
	if h.Racers < 0 || h.Racers == 1 || h.Rounds < 0 {
		t.Fatalf("accounttest: RecoveryHarness.Racers %d and RecoveryHarness.Rounds %d: want zero for the default, at least two racers and a positive number of rounds", h.Racers, h.Rounds)
	}

	checks := []struct {
		name string
		run  func(*testing.T, RecoveryHarness)
	}{
		{"Use/Once", checkRecoveryOnce},
		{"Use/UnknownCode", checkRecoveryUnknown},
		{"Use/StaysInItsAccount", checkRecoveryAccountsApart},
		{"Use/ConcurrentOnce", checkRecoveryConcurrentOnce},
		{"Replace/DropsTheEarlierSet", checkRecoveryReplace},
		{"Replace/EmptyRemovesAll", checkRecoveryReplaceEmpty},
		{"Left/UnknownAccount", checkRecoveryLeftUnknown},
	}

	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			c.run(t, h)
		})
	}
}

// recoveryAccount returns a fresh account id through h.NewAccount, or a
// random one.
func recoveryAccount(t *testing.T, h RecoveryHarness, store account.RecoveryStore) string {
	t.Helper()

	if h.NewAccount != nil {
		return h.NewAccount(t, store)
	}

	return "fake-recovery-" + pendingKey(t)[:16]
}

// recoveryHashes returns n random hashes. The hash is opaque to a store, so
// random bytes stand in for it.
func recoveryHashes(t *testing.T, n int) [][sha256.Size]byte {
	t.Helper()

	hashes := make([][sha256.Size]byte, n)
	for i := range hashes {
		if _, err := rand.Read(hashes[i][:]); err != nil {
			t.Fatalf("read random hash: %v", err)
		}
	}

	return hashes
}

// replaceCodes stores hashes as the codes of id and fails t on error.
func replaceCodes(t *testing.T, store account.RecoveryStore, id string, hashes [][sha256.Size]byte) {
	t.Helper()

	if err := store.ReplaceRecoveryCodes(t.Context(), id, hashes); err != nil {
		t.Fatalf("ReplaceRecoveryCodes: %v", err)
	}
}

// wantLeft fails t unless id holds want codes.
func wantLeft(t *testing.T, store account.RecoveryStore, id string, want int) {
	t.Helper()

	got, err := store.RecoveryCodesLeft(t.Context(), id)
	if err != nil {
		t.Fatalf("RecoveryCodesLeft: %v", err)
	}
	if got != want {
		t.Errorf("RecoveryCodesLeft = %d, want %d", got, want)
	}
}

func checkRecoveryOnce(t *testing.T, h RecoveryHarness) {
	store := h.NewStore(t)
	id := recoveryAccount(t, h, store)
	hashes := recoveryHashes(t, account.RecoveryCodeCount)
	replaceCodes(t, store, id, hashes)
	wantLeft(t, store, id, len(hashes))

	if err := store.UseRecoveryCode(t.Context(), id, hashes[3]); err != nil {
		t.Fatalf("UseRecoveryCode: %v", err)
	}
	wantNotFound(t, "second UseRecoveryCode of one code", store.UseRecoveryCode(t.Context(), id, hashes[3]))
	wantLeft(t, store, id, len(hashes)-1)

	// The other codes still work.
	if err := store.UseRecoveryCode(t.Context(), id, hashes[0]); err != nil {
		t.Errorf("UseRecoveryCode of another code of the set: %v", err)
	}
	wantLeft(t, store, id, len(hashes)-2)
}

func checkRecoveryUnknown(t *testing.T, h RecoveryHarness) {
	store := h.NewStore(t)
	id := recoveryAccount(t, h, store)
	replaceCodes(t, store, id, recoveryHashes(t, 3))

	wantNotFound(t, "UseRecoveryCode of a code never stored", store.UseRecoveryCode(t.Context(), id, recoveryHashes(t, 1)[0]))
	wantNotFound(t, "UseRecoveryCode of an account without codes", store.UseRecoveryCode(t.Context(), recoveryAccount(t, h, store), recoveryHashes(t, 1)[0]))
	wantLeft(t, store, id, 3)
}

func checkRecoveryAccountsApart(t *testing.T, h RecoveryHarness) {
	store := h.NewStore(t)
	owner, other := recoveryAccount(t, h, store), recoveryAccount(t, h, store)
	ownerCodes, otherCodes := recoveryHashes(t, 3), recoveryHashes(t, 2)
	replaceCodes(t, store, owner, ownerCodes)
	replaceCodes(t, store, other, otherCodes)

	wantNotFound(t, "UseRecoveryCode of a code of another account", store.UseRecoveryCode(t.Context(), other, ownerCodes[0]))
	wantLeft(t, store, owner, 3)

	if err := store.UseRecoveryCode(t.Context(), owner, ownerCodes[0]); err != nil {
		t.Fatalf("UseRecoveryCode of the owner: %v", err)
	}
	wantLeft(t, store, other, 2)

	// A new set of one account leaves the other one alone.
	replaceCodes(t, store, owner, recoveryHashes(t, 1))
	wantLeft(t, store, other, 2)
	if err := store.UseRecoveryCode(t.Context(), other, otherCodes[1]); err != nil {
		t.Errorf("UseRecoveryCode of the other account after the owner replaced its set: %v", err)
	}
}

func checkRecoveryConcurrentOnce(t *testing.T, h RecoveryHarness) {
	store := h.NewStore(t)

	type target struct {
		id   string
		hash [sha256.Size]byte
	}

	race(t, Harness{Racers: h.Racers, Rounds: h.Rounds},
		func(int) target {
			id := recoveryAccount(t, h, store)
			hashes := recoveryHashes(t, 2)
			replaceCodes(t, store, id, hashes)

			return target{id: id, hash: hashes[0]}
		},
		func(ctx context.Context, v target, _ int) error {
			return store.UseRecoveryCode(ctx, v.id, v.hash)
		},
		func(round int, v target, errs []error) {
			if ok, refused := countOutcomes(t, errs, account.ErrNotFound); ok != 1 || refused != len(errs)-1 {
				t.Errorf("round %d: %d of %d racing uses of one code succeeded, want exactly 1", round, ok, len(errs))
			}
			if left, err := store.RecoveryCodesLeft(t.Context(), v.id); err != nil || left != 1 {
				t.Errorf("round %d: RecoveryCodesLeft = %d, %v after racing uses, want 1", round, left, err)
			}
		})
}

func checkRecoveryReplace(t *testing.T, h RecoveryHarness) {
	store := h.NewStore(t)
	id := recoveryAccount(t, h, store)
	first, second := recoveryHashes(t, account.RecoveryCodeCount), recoveryHashes(t, 4)
	replaceCodes(t, store, id, first)
	replaceCodes(t, store, id, second)

	wantLeft(t, store, id, len(second))
	for i, hash := range first {
		wantNotFound(t, "UseRecoveryCode of code "+strconv.Itoa(i)+" of a replaced set", store.UseRecoveryCode(t.Context(), id, hash))
	}
	if err := store.UseRecoveryCode(t.Context(), id, second[2]); err != nil {
		t.Errorf("UseRecoveryCode of a code of the new set: %v", err)
	}
	wantLeft(t, store, id, len(second)-1)
}

func checkRecoveryReplaceEmpty(t *testing.T, h RecoveryHarness) {
	store := h.NewStore(t)
	id := recoveryAccount(t, h, store)
	hashes := recoveryHashes(t, 3)
	replaceCodes(t, store, id, hashes)
	replaceCodes(t, store, id, nil)

	wantLeft(t, store, id, 0)
	wantNotFound(t, "UseRecoveryCode after an empty replace", store.UseRecoveryCode(t.Context(), id, hashes[0]))
}

func checkRecoveryLeftUnknown(t *testing.T, h RecoveryHarness) {
	store := h.NewStore(t)

	wantLeft(t, store, recoveryAccount(t, h, store), 0)
}
