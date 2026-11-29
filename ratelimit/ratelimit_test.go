// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package ratelimit

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// call is one Take invocation at a point in time, expressed as an offset
// from the previous call in the same case.
type call struct {
	after    time.Duration
	key      string
	wantOK   bool
	wantWait time.Duration
}

func TestTake(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		burst   int
		per     time.Duration
		maxKeys int
		calls   []call
	}{
		{
			name:  "burst is exhausted then refused with a wait for the next token",
			burst: 3, per: time.Minute, maxKeys: 10,
			calls: []call{
				{0, "a", true, 0},
				{0, "a", true, 0},
				{0, "a", true, 0},
				{0, "a", false, 20 * time.Second},
			},
		},
		{
			name:  "a token refills after its share of the period elapses",
			burst: 3, per: time.Minute, maxKeys: 10,
			calls: []call{
				{0, "a", true, 0},
				{0, "a", true, 0},
				{0, "a", true, 0},
				{19 * time.Second, "a", false, time.Second},
				{2 * time.Second, "a", true, 0},
			},
		},
		{
			name:  "keys do not share tokens",
			burst: 1, per: time.Minute, maxKeys: 10,
			calls: []call{
				{0, "a", true, 0},
				{0, "a", false, time.Minute},
				{0, "b", true, 0},
				{0, "c", true, 0},
			},
		},
		{
			name:  "a long idle period caps the refill at the burst",
			burst: 2, per: time.Minute, maxKeys: 10,
			calls: []call{
				{0, "a", true, 0},
				{0, "a", true, 0},
				{24 * time.Hour, "a", true, 0},
				{0, "a", true, 0},
				{0, "a", false, 30 * time.Second},
			},
		},
		{
			name:  "a clock step backwards never grants a free token",
			burst: 1, per: time.Minute, maxKeys: 10,
			calls: []call{
				{0, "a", true, 0},
				{-10 * time.Second, "a", false, time.Minute},
			},
		},
		{
			name:  "a fractional wait rounds up",
			burst: 3, per: time.Minute, maxKeys: 10,
			calls: []call{
				{0, "a", true, 0},
				{0, "a", true, 0},
				{0, "a", true, 0},
				{time.Second, "a", false, 19 * time.Second},
			},
		},
		{
			name:  "a burst of zero refuses every call",
			burst: 0, per: time.Minute, maxKeys: 10,
			calls: []call{
				{0, "a", false, noRefillWait},
				{time.Hour, "a", false, noRefillWait},
			},
		},
		{
			name:  "maxKeys of one still limits that single key",
			burst: 1, per: time.Minute, maxKeys: 1,
			calls: []call{
				{0, "a", true, 0},
				{0, "a", false, time.Minute},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 1, 15, 9, 0, 0, 0, time.UTC)
			l := New(tc.burst, tc.per, tc.maxKeys)
			l.Now = func() time.Time { return now }

			for i, c := range tc.calls {
				now = now.Add(c.after)
				gotOK, gotWait := l.Take(c.key)
				if gotOK != c.wantOK {
					t.Fatalf("call %d: Take(%q) ok = %v, want %v", i, c.key, gotOK, c.wantOK)
				}
				// The wait is derived from a float refill, so allow a small
				// rounding slack; only the magnitude is a promise.
				if diff := gotWait - c.wantWait; diff < -time.Millisecond || diff > time.Millisecond {
					t.Fatalf("call %d: Take(%q) wait = %v, want %v", i, c.key, gotWait, c.wantWait)
				}
			}
		})
	}
}

// step is one Peek or Take invocation at a point in time, expressed as an
// offset from the previous step in the same case. wantLen is the number of
// tracked keys right after the step.
type step struct {
	after    time.Duration
	take     bool
	key      string
	wantOK   bool
	wantWait time.Duration
	wantLen  int
}

func TestPeek(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		burst   int
		per     time.Duration
		maxKeys int
		steps   []step
	}{
		{
			name:  "an unseen key reads as allowed and is not tracked",
			burst: 2, per: time.Minute, maxKeys: 10,
			steps: []step{
				{0, false, "a", true, 0, 0},
				{0, false, "a", true, 0, 0},
			},
		},
		{
			name:  "peeking never spends a token",
			burst: 1, per: time.Minute, maxKeys: 10,
			steps: []step{
				{0, true, "a", true, 0, 1},
				{0, false, "b", true, 0, 1},
				{0, false, "b", true, 0, 1},
				{0, false, "b", true, 0, 1},
				{0, true, "b", true, 0, 2},
				{0, true, "b", false, time.Minute, 2},
			},
		},
		{
			name:  "an exhausted key reads as refused with the wait of Take",
			burst: 3, per: time.Minute, maxKeys: 10,
			steps: []step{
				{0, true, "a", true, 0, 1},
				{0, true, "a", true, 0, 1},
				{0, true, "a", true, 0, 1},
				{0, false, "a", false, 20 * time.Second, 1},
				{0, true, "a", false, 20 * time.Second, 1},
			},
		},
		{
			name:  "peeking does not move the refill clock of the key",
			burst: 1, per: time.Minute, maxKeys: 10,
			steps: []step{
				{0, true, "a", true, 0, 1},
				{10 * time.Second, false, "a", false, 50 * time.Second, 1},
				{10 * time.Second, false, "a", false, 40 * time.Second, 1},
				{10 * time.Second, true, "a", false, 30 * time.Second, 1},
			},
		},
		{
			name:  "the answer follows the refill",
			burst: 3, per: time.Minute, maxKeys: 10,
			steps: []step{
				{0, true, "a", true, 0, 1},
				{0, true, "a", true, 0, 1},
				{0, true, "a", true, 0, 1},
				{19 * time.Second, false, "a", false, time.Second, 1},
				{time.Second, false, "a", true, 0, 1},
				{0, true, "a", true, 0, 1},
				{0, false, "a", false, 20 * time.Second, 1},
			},
		},
		{
			name:  "peeking a fully refilled key sweeps nothing",
			burst: 2, per: time.Minute, maxKeys: 10,
			steps: []step{
				{0, true, "a", true, 0, 1},
				{0, true, "b", true, 0, 2},
				{2 * time.Minute, false, "a", true, 0, 2},
				{0, false, "b", true, 0, 2},
				{0, false, "c", true, 0, 2},
			},
		},
		{
			name:  "a clock step backwards never reads as a free token",
			burst: 1, per: time.Minute, maxKeys: 10,
			steps: []step{
				{0, true, "a", true, 0, 1},
				{-10 * time.Second, false, "a", false, time.Minute, 1},
			},
		},
		{
			name:  "a burst of zero reads as refused and tracks nothing",
			burst: 0, per: time.Minute, maxKeys: 10,
			steps: []step{
				{0, false, "a", false, noRefillWait, 0},
				{time.Hour, false, "a", false, noRefillWait, 0},
			},
		},
		{
			name:  "keys do not share tokens",
			burst: 1, per: time.Minute, maxKeys: 10,
			steps: []step{
				{0, true, "a", true, 0, 1},
				{0, false, "a", false, time.Minute, 1},
				{0, false, "b", true, 0, 1},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			now := time.Date(2026, 1, 15, 9, 0, 0, 0, time.UTC)
			l := New(tc.burst, tc.per, tc.maxKeys)
			l.Now = func() time.Time { return now }

			for i, s := range tc.steps {
				now = now.Add(s.after)
				var gotOK bool
				var gotWait time.Duration
				op := "Peek"
				if s.take {
					op = "Take"
					gotOK, gotWait = l.Take(s.key)
				} else {
					gotOK, gotWait = l.Peek(s.key)
				}
				if gotOK != s.wantOK {
					t.Fatalf("step %d: %s(%q) ok = %v, want %v", i, op, s.key, gotOK, s.wantOK)
				}
				if diff := gotWait - s.wantWait; diff < -time.Millisecond || diff > time.Millisecond {
					t.Fatalf("step %d: %s(%q) wait = %v, want %v", i, op, s.key, gotWait, s.wantWait)
				}
				if n := l.Len(); n != s.wantLen {
					t.Fatalf("step %d: %s(%q) left Len = %d, want %d", i, op, s.key, n, s.wantLen)
				}
			}
		})
	}
}

func TestPeekKeepsTheMemoryCap(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 15, 9, 0, 0, 0, time.UTC)
	const maxKeys = 50
	l := New(2, time.Hour, maxKeys)
	l.Now = func() time.Time { return now }

	// The pattern of the package documentation: ask first, spend only on a
	// failure. Every key is asked, every second key then fails.
	for i := range 5000 {
		key := fmt.Sprintf("key-%d", i)
		if ok, _ := l.Peek(key); !ok {
			t.Fatalf("Peek(%q) refused an unseen key", key)
		}
		if i%2 == 0 {
			l.Take(key)
		}
		if n := l.Len(); n > maxKeys {
			t.Fatalf("Len = %d after %d keys, want at most %d", n, i+1, maxKeys)
		}
	}

	// A flood of keys that are only asked about never fills the map.
	fresh := New(2, time.Hour, maxKeys)
	fresh.Now = func() time.Time { return now }
	for i := range 5000 {
		fresh.Peek(fmt.Sprintf("only-peeked-%d", i))
	}
	if n := fresh.Len(); n != 0 {
		t.Fatalf("Len = %d after peeking 5000 unseen keys, want 0", n)
	}
}

func TestPeekDoesNotEvictAtTheCap(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 15, 9, 0, 0, 0, time.UTC)
	l := New(1, time.Hour, 2)
	l.Now = func() time.Time { return now }

	l.Take("a")
	l.Take("b")
	for i := range 100 {
		l.Peek(fmt.Sprintf("other-%d", i))
	}
	if ok, _ := l.Peek("a"); ok {
		t.Fatal("Peek(a) allowed an exhausted key: peeking other keys evicted its bucket")
	}
	if ok, _ := l.Peek("b"); ok {
		t.Fatal("Peek(b) allowed an exhausted key: peeking other keys evicted its bucket")
	}
}

func TestPeekThenTakeUnderConcurrency(t *testing.T) {
	t.Parallel()

	const (
		burst      = 100
		goroutines = 16
		attempts   = 40
	)

	// A fixed clock keeps the refill out of the count: exactly burst tokens
	// exist for the whole run.
	now := time.Date(2026, 1, 15, 9, 0, 0, 0, time.UTC)
	l := New(burst, time.Hour, 10)
	l.Now = func() time.Time { return now }

	var spent, passedThenRefused atomic.Int64
	var wg sync.WaitGroup
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range attempts {
				if ok, _ := l.Peek("shared"); !ok {
					continue
				}
				// The caller passed the check and now fails, so it spends.
				if ok, wait := l.Take("shared"); ok {
					spent.Add(1)
				} else {
					if wait <= 0 {
						t.Errorf("Take refused with a wait of %v, want a positive wait", wait)
					}
					passedThenRefused.Add(1)
				}
			}
		}()
	}
	wg.Wait()

	if got := spent.Load(); got != burst {
		t.Fatalf("Take spent %d tokens (%d passed Peek and were then refused), want exactly %d",
			got, passedThenRefused.Load(), burst)
	}
	if ok, _ := l.Peek("shared"); ok {
		t.Fatal("Peek allowed the key after the whole burst was spent")
	}
	if n := l.Len(); n != 1 {
		t.Fatalf("Len = %d, want 1", n)
	}
}

func TestTakeReportsAConcurrentTakeOfTheLastToken(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 15, 9, 0, 0, 0, time.UTC)
	l := New(1, time.Minute, 10)
	l.Now = func() time.Time { return now }

	if ok, _ := l.Peek("a"); !ok {
		t.Fatal("Peek refused a key with a full bucket")
	}
	// Another caller takes the last token between the check and the Take.
	if !l.Allow("a") {
		t.Fatal("the concurrent Allow was refused")
	}
	ok, wait := l.Take("a")
	if ok {
		t.Fatal("Take spent a token that a concurrent call had already taken")
	}
	if wait != time.Minute {
		t.Fatalf("Take wait = %v, want %v", wait, time.Minute)
	}
}

func TestAllowWrapsTake(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 15, 9, 0, 0, 0, time.UTC)
	l := New(1, time.Minute, 10)
	l.Now = func() time.Time { return now }

	if !l.Allow("a") {
		t.Fatal("Allow refused the first call inside an empty burst")
	}
	if l.Allow("a") {
		t.Fatal("Allow granted a second call before any refill")
	}
}

func TestSweepsIdleBuckets(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 15, 9, 0, 0, 0, time.UTC)
	l := New(2, time.Minute, 1000)
	l.Now = func() time.Time { return now }

	for i := range 500 {
		l.Allow(fmt.Sprintf("key-%d", i))
	}
	if n := l.Len(); n != 500 {
		t.Fatalf("Len = %d, want 500 after 500 distinct keys", n)
	}

	// Every one of those buckets has now had long enough to refill fully,
	// so the next call's sweep should drop all of them.
	now = now.Add(2 * time.Minute)
	l.Allow("late-arrival")
	if n := l.Len(); n != 1 {
		t.Fatalf("Len = %d after the sweep, want 1: idle buckets were kept", n)
	}
}

func TestBoundedMemory(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 15, 9, 0, 0, 0, time.UTC)
	const maxKeys = 50
	l := New(2, time.Hour, maxKeys)
	l.Now = func() time.Time { return now }

	for i := range 5000 {
		l.Allow(fmt.Sprintf("key-%d", i))
		if n := l.Len(); n > maxKeys {
			t.Fatalf("Len = %d after %d one-shot keys, want at most %d", n, i+1, maxKeys)
		}
	}
}

func TestMaxKeysBelowOneIsClamped(t *testing.T) {
	t.Parallel()

	for _, maxKeys := range []int{0, -1, -100} {
		l := New(1, time.Minute, maxKeys)
		if !l.Allow("a") {
			t.Fatalf("maxKeys=%d: Allow refused the only tracked key", maxKeys)
		}
		if n := l.Len(); n != 1 {
			t.Fatalf("maxKeys=%d: Len = %d, want 1", maxKeys, n)
		}
	}
}

func TestZeroPeriodDoesNotProduceNaN(t *testing.T) {
	t.Parallel()

	l := New(2, 0, 10)
	for i := range 2 {
		if !l.Allow("a") {
			t.Fatalf("call %d of the burst was refused with a zero period", i)
		}
	}
	if l.Allow("a") {
		t.Fatal("a third call was allowed beyond the burst")
	}
}

func TestConcurrentUse(t *testing.T) {
	const (
		goroutines     = 16
		callsPerWorker = 500
	)

	l := New(1000, time.Minute, 100)
	done := make(chan struct{}, goroutines)
	for g := range goroutines {
		go func(worker int) {
			defer func() { done <- struct{}{} }()
			for i := range callsPerWorker {
				// Every goroutine hammers the same key, so the invariant
				// after the run is that it is still the only tracked key:
				// the locking must serialize reads and writes of its
				// bucket, never losing or duplicating the entry.
				l.Allow("shared")
				// Each goroutine also touches its own key, to exercise the
				// map growing and sweeping concurrently with the shared key.
				l.Take(fmt.Sprintf("worker-%d-call-%d", worker, i))
			}
		}(g)
	}
	for range goroutines {
		<-done
	}

	if n := l.Len(); n < 1 {
		t.Fatalf("Len = %d after concurrent use, want at least 1: the shared key vanished", n)
	}
	if n := l.Len(); n > 100 {
		t.Fatalf("Len = %d after concurrent use, want at most maxKeys=100", n)
	}
}
