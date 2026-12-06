// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package accounttest_test

import (
	"context"
	"crypto/sha256"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/accounttest"
)

// TestRunRecovery_memoryStore runs the recovery suite against the memory
// store, one store per check and one store shared by every check.
func TestRunRecovery_memoryStore(t *testing.T) {
	t.Parallel()

	t.Run("fresh store", func(t *testing.T) {
		t.Parallel()

		accounttest.RunRecovery(t, accounttest.RecoveryHarness{
			NewStore: func(*testing.T) account.RecoveryStore { return accounttest.NewMemoryRecoveryStore() },
			Rounds:   100,
		})
	})

	t.Run("shared store", func(t *testing.T) {
		t.Parallel()

		shared := accounttest.NewMemoryRecoveryStore()
		accounttest.RunRecovery(t, accounttest.RecoveryHarness{
			NewStore: func(*testing.T) account.RecoveryStore { return shared },
			Rounds:   100,
		})
	})

	t.Run("accounts from the harness", func(t *testing.T) {
		t.Parallel()

		var (
			mu    sync.Mutex
			asked int
		)
		accounttest.RunRecovery(t, accounttest.RecoveryHarness{
			NewStore: func(*testing.T) account.RecoveryStore { return accounttest.NewMemoryRecoveryStore() },
			NewAccount: func(t *testing.T, _ account.RecoveryStore) string {
				mu.Lock()
				defer mu.Unlock()
				asked++

				return t.Name() + "-" + strings.Repeat("x", asked)
			},
			Rounds: 10,
		})

		if asked == 0 {
			t.Error("RunRecovery never asked RecoveryHarness.NewAccount for an account")
		}
	})
}

// recoveryFlaw is one way a recovery store breaks the contract.
type recoveryFlaw int

const (
	recoveryNonAtomicUse recoveryFlaw = iota
	recoveryKeepsOnUse
	recoveryReplaceAppends
	recoveryIgnoresAccount
	recoveryOtherError
	recoveryCountsTheSet
)

// brokenRecovery is a recovery store with one flaw, its own mutex and a map.
type brokenRecovery struct {
	flaw recoveryFlaw

	mu    sync.Mutex
	codes map[string]map[[sha256.Size]byte]bool
	set   map[string]int
}

func (s *brokenRecovery) account(id string) string {
	if s.flaw == recoveryIgnoresAccount {
		return ""
	}

	return id
}

func (s *brokenRecovery) ReplaceRecoveryCodes(_ context.Context, id string, hashes [][sha256.Size]byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	id = s.account(id)
	codes := s.codes[id]
	if codes == nil || s.flaw != recoveryReplaceAppends {
		codes = map[[sha256.Size]byte]bool{}
	}
	for _, h := range hashes {
		codes[h] = true
	}
	s.codes[id] = codes
	s.set[id] = len(hashes)

	return nil
}

func (s *brokenRecovery) UseRecoveryCode(_ context.Context, id string, hash [sha256.Size]byte) error {
	s.mu.Lock()
	id = s.account(id)
	ok := s.codes[id][hash]
	if s.flaw == recoveryNonAtomicUse {
		// Read, let go of the lock, then delete in a second step.
		s.mu.Unlock()
		runtime.Gosched()
		s.mu.Lock()
	}
	if ok && s.flaw != recoveryKeepsOnUse {
		delete(s.codes[id], hash)
	}
	s.mu.Unlock()

	switch {
	case !ok && s.flaw == recoveryOtherError:
		return context.Canceled
	case !ok:
		return account.ErrNotFound
	}

	return nil
}

func (s *brokenRecovery) RecoveryCodesLeft(_ context.Context, id string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	id = s.account(id)
	if s.flaw == recoveryCountsTheSet {
		return s.set[id], nil
	}

	return len(s.codes[id]), nil
}

// brokenRecoveryStores lists each broken store with the checks that must
// catch it.
func brokenRecoveryStores() []struct {
	name     string
	flaw     recoveryFlaw
	mustFail []string
} {
	return []struct {
		name     string
		flaw     recoveryFlaw
		mustFail []string
	}{
		{"use reads then deletes", recoveryNonAtomicUse, []string{"Use/ConcurrentOnce"}},
		{"use keeps the code", recoveryKeepsOnUse, []string{"Use/Once", "Use/ConcurrentOnce"}},
		{"replace adds to the old set", recoveryReplaceAppends, []string{"Replace/DropsTheEarlierSet"}},
		{"one set for every account", recoveryIgnoresAccount, []string{"Use/StaysInItsAccount"}},
		{"unknown code is another error", recoveryOtherError, []string{"Use/UnknownCode"}},
		{"left counts the set, not the unused codes", recoveryCountsTheSet, []string{"Use/Once"}},
	}
}

// brokenRecoveryEnv names the broken recovery store a child process runs the
// suite against.
const brokenRecoveryEnv = "ACCOUNTTEST_BROKEN_RECOVERY_STORE"

// TestRunRecovery_catchesBrokenStores runs the recovery suite in a child
// process against stores that each break one guard, and expects the named
// checks to fail, as TestRunPending_catchesBrokenStores does.
func TestRunRecovery_catchesBrokenStores(t *testing.T) {
	t.Parallel()

	for _, b := range brokenRecoveryStores() {
		t.Run(b.name, func(t *testing.T) {
			t.Parallel()

			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestBrokenRecoveryChild$", "-test.v", "-test.count=1")
			cmd.Env = append(os.Environ(), brokenRecoveryEnv+"="+b.name)

			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("the suite passed the broken recovery store %q:\n%s", b.name, out)
			}

			for _, check := range b.mustFail {
				failed := regexp.MustCompile(`--- FAIL: TestBrokenRecoveryChild/` + regexp.QuoteMeta(check) + ` `)
				if !failed.Match(out) {
					t.Errorf("check %s did not fail for the broken recovery store %q:\n%s", check, b.name, out)
				}
			}
			if strings.Contains(string(out), "DATA RACE") {
				t.Errorf("the broken recovery store %q raced in memory, so the failure proves nothing:\n%s", b.name, out)
			}
		})
	}
}

// TestBrokenRecoveryChild is the child process of
// TestRunRecovery_catchesBrokenStores. It is skipped in an ordinary run.
func TestBrokenRecoveryChild(t *testing.T) {
	name := os.Getenv(brokenRecoveryEnv)
	if name == "" {
		t.Skip("runs only as the child of TestRunRecovery_catchesBrokenStores")
	}

	for _, b := range brokenRecoveryStores() {
		if b.name != name {
			continue
		}

		accounttest.RunRecovery(t, accounttest.RecoveryHarness{
			NewStore: func(*testing.T) account.RecoveryStore {
				return &brokenRecovery{
					flaw:  b.flaw,
					codes: map[string]map[[sha256.Size]byte]bool{},
					set:   map[string]int{},
				}
			},
		})

		return
	}

	t.Fatalf("no broken recovery store named %q", name)
}

// invalidRecoveryEnv names the invalid harness a child process runs the
// recovery suite with.
const invalidRecoveryEnv = "ACCOUNTTEST_INVALID_RECOVERY_HARNESS"

// TestRunRecovery_refusesInvalidHarness runs the recovery suite in a child
// process with a harness it must refuse before any check runs.
func TestRunRecovery_refusesInvalidHarness(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"no store", "one racer", "negative rounds"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestInvalidRecoveryHarnessChild$", "-test.v", "-test.count=1")
			cmd.Env = append(os.Environ(), invalidRecoveryEnv+"="+name)

			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), "accounttest: RecoveryHarness.") {
				t.Fatalf("the recovery suite accepted %s:\n%s", name, out)
			}
			if strings.Contains(string(out), "--- PASS: TestInvalidRecoveryHarnessChild/") {
				t.Errorf("a check ran with %s:\n%s", name, out)
			}
		})
	}
}

// TestInvalidRecoveryHarnessChild is the child process of
// TestRunRecovery_refusesInvalidHarness. It is skipped in an ordinary run.
func TestInvalidRecoveryHarnessChild(t *testing.T) {
	h := accounttest.RecoveryHarness{
		NewStore: func(*testing.T) account.RecoveryStore { return accounttest.NewMemoryRecoveryStore() },
	}

	switch os.Getenv(invalidRecoveryEnv) {
	case "":
		t.Skip("runs only as the child of TestRunRecovery_refusesInvalidHarness")
	case "no store":
		h.NewStore = nil
	case "one racer":
		h.Racers = 1
	case "negative rounds":
		h.Rounds = -1
	}

	accounttest.RunRecovery(t, h)
}
