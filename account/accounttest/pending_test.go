// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package accounttest_test

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/accounttest"
)

// newMemoryPending returns the default pending store of the account package.
func newMemoryPending(t *testing.T) account.PendingStore {
	t.Helper()

	store, err := account.NewMemoryPendingStore(account.MemoryPendingConfig{})
	if err != nil {
		t.Fatalf("NewMemoryPendingStore: %v", err)
	}

	return store
}

// TestRunPending_memoryStore runs the pending suite against the default
// store, one store per check and one store shared by every check.
func TestRunPending_memoryStore(t *testing.T) {
	t.Parallel()

	t.Run("fresh store", func(t *testing.T) {
		t.Parallel()

		accounttest.RunPending(t, accounttest.PendingHarness{
			NewStore: newMemoryPending,
			// The memory store is atomic by its one mutex. This run checks
			// that, the broken stores check the suite's power.
			Rounds: 100,
		})
	})

	t.Run("shared store", func(t *testing.T) {
		t.Parallel()

		shared := newMemoryPending(t)
		accounttest.RunPending(t, accounttest.PendingHarness{
			NewStore: func(*testing.T) account.PendingStore { return shared },
			Rounds:   100,
		})
	})
}

// pendingFlaw is one way a pending store breaks the contract.
type pendingFlaw int

const (
	pendingNonAtomicTake pendingFlaw = iota
	pendingKeepsOnTake
	pendingIgnoresExpiry
	pendingDropsAttempts
	pendingOneSlot
	pendingOtherError
)

// brokenPending is a pending store with one flaw, its own mutex and a map.
type brokenPending struct {
	flaw pendingFlaw

	mu      sync.Mutex
	records map[string]account.PendingLogin
	last    string
}

func (s *brokenPending) Put(_ context.Context, key string, p account.PendingLogin) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.flaw == pendingDropsAttempts {
		p.AttemptsLeft = account.PendingAttempts
	}
	if s.flaw == pendingOneSlot {
		delete(s.records, s.last)
	}
	s.records[key] = p
	s.last = key

	return nil
}

func (s *brokenPending) Take(_ context.Context, key string) (account.PendingLogin, error) {
	s.mu.Lock()
	p, ok := s.records[key]
	if s.flaw == pendingNonAtomicTake {
		// Read, let go of the lock, then delete in a second step.
		s.mu.Unlock()
		runtime.Gosched()
		s.mu.Lock()
	}
	if s.flaw != pendingKeepsOnTake {
		delete(s.records, key)
	}
	s.mu.Unlock()

	switch {
	case !ok && s.flaw == pendingOtherError:
		return account.PendingLogin{}, context.Canceled
	case !ok:
		return account.PendingLogin{}, account.ErrNotFound
	case s.flaw != pendingIgnoresExpiry && !time.Now().Before(p.ExpiresAt):
		return account.PendingLogin{}, account.ErrNotFound
	}

	return p, nil
}

// brokenPendingStores lists each broken store with the checks that must
// catch it.
func brokenPendingStores() []struct {
	name     string
	flaw     pendingFlaw
	mustFail []string
} {
	return []struct {
		name     string
		flaw     pendingFlaw
		mustFail []string
	}{
		{"take reads then deletes", pendingNonAtomicTake, []string{"Take/ConcurrentOnce"}},
		{"take keeps the record", pendingKeepsOnTake, []string{"Take/Once", "Take/ConcurrentOnce"}},
		{"take ignores the expiry", pendingIgnoresExpiry, []string{"Take/Expired"}},
		{"put resets the attempts", pendingDropsAttempts, []string{"Take/ReturnsFieldsAsGiven"}},
		{"one record at a time", pendingOneSlot, []string{"Take/KeysStayApart"}},
		{"unknown key is another error", pendingOtherError, []string{"Take/UnknownKey"}},
	}
}

// brokenPendingEnv names the broken pending store a child process runs the
// suite against.
const brokenPendingEnv = "ACCOUNTTEST_BROKEN_PENDING_STORE"

// TestRunPending_catchesBrokenStores runs the pending suite in a child
// process against stores that each break one guard, and expects the named
// checks to fail, as TestRun_catchesBrokenStores does for the account store.
func TestRunPending_catchesBrokenStores(t *testing.T) {
	t.Parallel()

	for _, b := range brokenPendingStores() {
		t.Run(b.name, func(t *testing.T) {
			t.Parallel()

			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestBrokenPendingChild$", "-test.v", "-test.count=1")
			cmd.Env = append(os.Environ(), brokenPendingEnv+"="+b.name)

			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("the suite passed the broken pending store %q:\n%s", b.name, out)
			}

			for _, check := range b.mustFail {
				failed := regexp.MustCompile(`--- FAIL: TestBrokenPendingChild/` + regexp.QuoteMeta(check) + ` `)
				if !failed.Match(out) {
					t.Errorf("check %s did not fail for the broken pending store %q:\n%s", check, b.name, out)
				}
			}
			if strings.Contains(string(out), "DATA RACE") {
				t.Errorf("the broken pending store %q raced in memory, so the failure proves nothing:\n%s", b.name, out)
			}
		})
	}
}

// TestBrokenPendingChild is the child process of
// TestRunPending_catchesBrokenStores. It is skipped in an ordinary run.
func TestBrokenPendingChild(t *testing.T) {
	name := os.Getenv(brokenPendingEnv)
	if name == "" {
		t.Skip("runs only as the child of TestRunPending_catchesBrokenStores")
	}

	for _, b := range brokenPendingStores() {
		if b.name != name {
			continue
		}

		accounttest.RunPending(t, accounttest.PendingHarness{
			NewStore: func(*testing.T) account.PendingStore {
				return &brokenPending{flaw: b.flaw, records: map[string]account.PendingLogin{}}
			},
		})

		return
	}

	t.Fatalf("no broken pending store named %q", name)
}

// invalidPendingEnv names the invalid harness a child process runs the
// pending suite with.
const invalidPendingEnv = "ACCOUNTTEST_INVALID_PENDING_HARNESS"

// TestRunPending_refusesInvalidHarness runs the pending suite in a child
// process with a harness it must refuse before any check runs.
func TestRunPending_refusesInvalidHarness(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"no store", "one racer", "negative rounds"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestInvalidPendingHarnessChild$", "-test.v", "-test.count=1")
			cmd.Env = append(os.Environ(), invalidPendingEnv+"="+name)

			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), "accounttest: PendingHarness.") {
				t.Fatalf("the pending suite accepted %s:\n%s", name, out)
			}
			if strings.Contains(string(out), "--- PASS: TestInvalidPendingHarnessChild/") {
				t.Errorf("a check ran with %s:\n%s", name, out)
			}
		})
	}
}

// TestInvalidPendingHarnessChild is the child process of
// TestRunPending_refusesInvalidHarness. It is skipped in an ordinary run.
func TestInvalidPendingHarnessChild(t *testing.T) {
	h := accounttest.PendingHarness{NewStore: newMemoryPending}

	switch os.Getenv(invalidPendingEnv) {
	case "":
		t.Skip("runs only as the child of TestRunPending_refusesInvalidHarness")
	case "no store":
		h.NewStore = nil
	case "one racer":
		h.Racers = 1
	case "negative rounds":
		h.Rounds = -1
	}

	accounttest.RunPending(t, h)
}
