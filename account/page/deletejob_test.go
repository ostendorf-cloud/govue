// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

// jobStore is a [Store] over the memory queue that records the calls of a run
// and fails on demand.
type jobStore struct {
	*MemoryDeletions

	mu         sync.Mutex
	events     []string
	limits     []int
	failClaim  error
	failDelete map[string]error
	repeat     bool
}

func (s *jobStore) LoginTaken(context.Context, string) (bool, error) { return false, nil }

func (s *jobStore) SetLogin(context.Context, string, string, string) error { return nil }

func (s *jobStore) note(event string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, event)
}

func (s *jobStore) log() []string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]string(nil), s.events...)
}

func (s *jobStore) ClaimDeletions(ctx context.Context, now time.Time, limit int, lease time.Duration) ([]string, error) {
	s.mu.Lock()
	s.limits = append(s.limits, limit)
	err, repeat := s.failClaim, s.repeat
	s.mu.Unlock()

	if err != nil {
		return nil, err
	}

	if repeat {
		// A store whose lease ended during the run: it returns every due id
		// again and again.
		return s.MemoryDeletions.ClaimDeletions(ctx, now.Add(-time.Hour), limit, 0)
	}

	return s.MemoryDeletions.ClaimDeletions(ctx, now, limit, lease)
}

func (s *jobStore) DeleteAccount(ctx context.Context, id string, now time.Time) error {
	s.note("account " + id)

	s.mu.Lock()
	err := s.failDelete[id]
	s.mu.Unlock()

	if err != nil {
		return err
	}

	return s.MemoryDeletions.DeleteAccount(ctx, id, now)
}

var jobNow = fixStart.Add(30 * 24 * time.Hour)

// newJob queues the ids, due at the given offsets from jobNow, and returns the
// store and a config over it.
func newJob(t *testing.T, due map[string]time.Duration) (*jobStore, *dataLog, JobConfig, *syncBuffer) {
	t.Helper()

	s := &jobStore{MemoryDeletions: NewMemoryDeletions(nil), failDelete: map[string]error{}}
	data := &dataLog{store: s, failFor: map[string]error{}}
	logs := &syncBuffer{}

	n := byte(0)

	for id, offset := range due {
		n++

		var hash TokenHash
		hash[0] = n

		if _, _, err := s.QueueDeletion(t.Context(), id, hash, jobNow.Add(offset)); err != nil {
			t.Fatalf("QueueDeletion: %v", err)
		}
	}

	return s, data, JobConfig{
		Store:      s,
		DeleteData: data.delete,
		Logger:     slog.New(slog.NewTextHandler(logs, nil)),
	}, logs
}

// dataLog is the DeleteData callback of a test.
type dataLog struct {
	store   *jobStore
	mu      sync.Mutex
	calls   map[string]int
	failFor map[string]error
	panicOn string
}

func (d *dataLog) delete(_ context.Context, id string) error {
	d.store.note("data " + id)

	d.mu.Lock()
	if d.calls == nil {
		d.calls = map[string]int{}
	}

	d.calls[id]++
	err, boom := d.failFor[id], d.panicOn == id
	d.mu.Unlock()

	if boom {
		panic(secretError{})
	}

	return err
}

func (d *dataLog) count(id string) int {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.calls[id]
}

func TestRunDeletions_NothingDue(t *testing.T) {
	t.Parallel()

	_, _, cfg, _ := newJob(t, map[string]time.Duration{"later": time.Hour})

	removed, err := runDeletions(t.Context(), cfg, func() time.Time { return jobNow })
	if removed != 0 || err != nil {
		t.Fatalf("run = %d %v, want 0 and nil", removed, err)
	}

	_, _, emptyCfg, _ := newJob(t, nil)

	if removed, err := runDeletions(t.Context(), emptyCfg, func() time.Time { return jobNow }); removed != 0 || err != nil {
		t.Fatalf("empty queue = %d %v, want 0 and nil", removed, err)
	}
}

func TestRunDeletions_RemovesTheDueOnes(t *testing.T) {
	t.Parallel()

	s, data, cfg, logs := newJob(t, map[string]time.Duration{
		"a": -time.Hour, "b": -time.Minute, "later": time.Hour,
	})

	removed, err := runDeletions(t.Context(), cfg, func() time.Time { return jobNow })
	if removed != 2 || err != nil {
		t.Fatalf("run = %d %v, want 2 and nil", removed, err)
	}

	if s.Queued("a") || s.Queued("b") || !s.Queued("later") {
		t.Error("the due accounts must be gone and the other one must stay queued")
	}

	// The data goes first, for each account.
	log := s.log()
	for _, id := range []string{"a", "b"} {
		di, ai := indexOf(log, "data "+id), indexOf(log, "account "+id)
		if di < 0 || ai < 0 || di > ai {
			t.Errorf("order for %s = %v, want the data before the account", id, log)
		}
	}

	if data.count("later") != 0 {
		t.Error("DeleteData ran for an account that is not due")
	}

	if logs.String() != "" {
		t.Errorf("a clean run logged: %s", logs.String())
	}
}

func indexOf(list []string, want string) int {
	for i, v := range list {
		if v == want {
			return i
		}
	}

	return -1
}

func TestRunDeletions_Failures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		setup       func(s *jobStore, d *dataLog)
		wantRemoved int
		wantQueued  []string
		wantLog     string
	}{
		{
			name:        "DeleteData fails",
			setup:       func(_ *jobStore, d *dataLog) { d.failFor["b"] = secretError{} },
			wantRemoved: 2,
			wantQueued:  []string{"b"},
			wantLog:     "DeleteData failed with page.secretError",
		},
		{
			name:        "DeleteData panics",
			setup:       func(_ *jobStore, d *dataLog) { d.panicOn = "b" },
			wantRemoved: 2,
			wantQueued:  []string{"b"},
			wantLog:     "DeleteData panicked with page.secretError",
		},
		{
			name:        "DeleteAccount fails",
			setup:       func(s *jobStore, _ *dataLog) { s.failDelete["b"] = secretError{} },
			wantRemoved: 2,
			wantQueued:  []string{"b"},
			wantLog:     "DeleteAccount failed with page.secretError",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s, data, cfg, logs := newJob(t, map[string]time.Duration{"a": -3 * time.Hour, "b": -2 * time.Hour, "c": -time.Hour})
			tt.setup(s, data)

			removed, err := runDeletions(t.Context(), cfg, func() time.Time { return jobNow })
			if removed != tt.wantRemoved {
				t.Errorf("removed = %d, want %d", removed, tt.wantRemoved)
			}

			if err == nil || !strings.Contains(err.Error(), tt.wantLog) {
				t.Errorf("error = %v, want one that names %q", err, tt.wantLog)
			}

			if !strings.Contains(logs.String(), tt.wantLog) {
				t.Errorf("log = %s, want %q", logs.String(), tt.wantLog)
			}

			for _, text := range []string{err.Error(), logs.String()} {
				if strings.Contains(text, secretText) {
					t.Errorf("the cause text leaked: %s", text)
				}
			}

			for _, id := range []string{"a", "b", "c"} {
				want := slicesContains(tt.wantQueued, id)
				if s.Queued(id) != want {
					t.Errorf("Queued(%s) = %v, want %v", id, !want, want)
				}
			}

			// A failed DeleteData never reaches DeleteAccount.
			if tt.name != "DeleteAccount fails" && indexOf(s.log(), "account b") >= 0 {
				t.Errorf("DeleteAccount ran after a failed DeleteData: %v", s.log())
			}
		})
	}
}

func slicesContains(list []string, want string) bool { return indexOf(list, want) >= 0 }

// A failing id comes back from a store whose lease ended during the run. The
// run handles it once and still ends.
func TestRunDeletions_EachIDOncePerRun(t *testing.T) {
	t.Parallel()

	s, data, cfg, _ := newJob(t, map[string]time.Duration{"a": -time.Hour, "b": -time.Hour})
	s.repeat = true
	data.failFor["a"] = errFake

	done := make(chan struct{})

	var (
		removed int
		err     error
	)

	go func() {
		defer close(done)

		removed, err = runDeletions(t.Context(), cfg, func() time.Time { return jobNow })
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the run does not end when a claim repeats an id")
	}

	if removed != 1 || err == nil {
		t.Errorf("run = %d %v, want 1 and an error", removed, err)
	}

	if n := data.count("a"); n != 1 {
		t.Errorf("DeleteData ran %d times for the failed id, want once", n)
	}
}

func TestRunDeletions_NotFoundIsNoFailure(t *testing.T) {
	t.Parallel()

	s, _, cfg, _ := newJob(t, map[string]time.Duration{"a": -time.Hour})
	s.failDelete["a"] = ErrNotFound

	removed, err := runDeletions(t.Context(), cfg, func() time.Time { return jobNow })
	if removed != 0 || err != nil {
		t.Errorf("run = %d %v, want 0 and nil for an account that is gone", removed, err)
	}
}

func TestRunDeletions_Batches(t *testing.T) {
	t.Parallel()

	due := map[string]time.Duration{}
	for i := range 250 {
		due[fmt.Sprintf("id-%03d", i)] = -time.Hour
	}

	s, _, cfg, _ := newJob(t, due)

	removed, err := runDeletions(t.Context(), cfg, func() time.Time { return jobNow })
	if removed != 250 || err != nil {
		t.Fatalf("run = %d %v, want 250 and nil", removed, err)
	}

	for _, limit := range s.limits {
		if limit != 100 {
			t.Errorf("claim limit = %d, want 100", limit)
		}
	}

	// 100, 100, 50 and the claim that finds nothing.
	if len(s.limits) != 4 {
		t.Errorf("%d claims, want 4", len(s.limits))
	}
}

func TestRunDeletions_ClaimFails(t *testing.T) {
	t.Parallel()

	s, _, cfg, logs := newJob(t, map[string]time.Duration{"a": -time.Hour})
	s.failClaim = secretError{}

	removed, err := runDeletions(t.Context(), cfg, func() time.Time { return jobNow })
	if removed != 0 || err == nil {
		t.Fatalf("run = %d %v, want 0 and an error", removed, err)
	}

	if strings.Contains(err.Error()+logs.String(), secretText) {
		t.Error("the cause text leaked")
	}
}

func TestRunDeletions_EndedContext(t *testing.T) {
	t.Parallel()

	_, data, cfg, _ := newJob(t, map[string]time.Duration{"a": -time.Hour})

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	removed, err := runDeletions(ctx, cfg, func() time.Time { return jobNow })
	if removed != 0 || !errors.Is(err, context.Canceled) {
		t.Errorf("run = %d %v, want 0 and context.Canceled", removed, err)
	}

	if data.count("a") != 0 {
		t.Error("DeleteData ran on an ended context")
	}
}

// Two runs at once remove each account once: the claim hides it from the other.
func TestRunDeletions_Overlap(t *testing.T) {
	t.Parallel()

	due := map[string]time.Duration{}
	for i := range 150 {
		due[fmt.Sprintf("id-%03d", i)] = -time.Hour
	}

	_, data, cfg, _ := newJob(t, due)

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		total int
	)

	for range 2 {
		wg.Go(func() {
			removed, err := runDeletions(t.Context(), cfg, func() time.Time { return jobNow })
			if err != nil {
				t.Errorf("run: %v", err)
			}

			mu.Lock()
			total += removed
			mu.Unlock()
		})
	}

	wg.Wait()

	if total != 150 {
		t.Errorf("the two runs removed %d accounts together, want 150", total)
	}

	for id := range due {
		if n := data.count(id); n != 1 {
			t.Errorf("DeleteData ran %d times for %s, want once", n, id)
		}
	}
}

// A revoked account is not queued any more, so a later run leaves it alone.
func TestRunDeletions_AfterARevoke(t *testing.T) {
	t.Parallel()

	fx := newDelFixture(t)
	token := fx.queue()

	if w := fx.revoke(token); w.Code != 200 {
		t.Fatalf("revoke = %d, want 200", w.Code)
	}

	called := false
	cfg := JobConfig{
		Store:      fx.store,
		DeleteData: func(context.Context, string) error { called = true; return nil },
	}

	removed, err := runDeletions(t.Context(), cfg, func() time.Time { return fx.clock.Now().Add(DefaultDeleteGrace + time.Hour) })
	if removed != 0 || err != nil || called {
		t.Errorf("run = %d %v (DeleteData called: %v), want nothing", removed, err, called)
	}
}

func TestRunDeletions_Config(t *testing.T) {
	t.Parallel()

	ok := func(context.Context, string) error { return nil }

	tests := []struct {
		name string
		cfg  JobConfig
		want string
	}{
		{"no store", JobConfig{DeleteData: ok}, "JobConfig.Store"},
		{"no DeleteData", JobConfig{Store: &jobStore{MemoryDeletions: NewMemoryDeletions(nil)}}, "JobConfig.DeleteData"},
		{"short lease", JobConfig{Store: &jobStore{MemoryDeletions: NewMemoryDeletions(nil)}, DeleteData: ok, Lease: 30 * time.Second}, "JobConfig.Lease"},
		{"negative lease", JobConfig{Store: &jobStore{MemoryDeletions: NewMemoryDeletions(nil)}, DeleteData: ok, Lease: -time.Minute}, "JobConfig.Lease"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			removed, err := RunDeletions(t.Context(), tt.cfg)
			if removed != 0 || err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("run = %d %v, want an error naming %q", removed, err, tt.want)
			}
		})
	}
}
