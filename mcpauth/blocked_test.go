// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mcpauth_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/mcpauth"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

const blockedRemote = "192.0.2.1:1000"

// blocked is a guard over a failure budget of three per minute that runs on a
// clock the test moves, so the budget never refills unless the test says so.
type blocked struct {
	*world
	// spy is nil for a guard with no hook.
	spy    *spy
	budget *ratelimit.Limiter
	clock  *time.Time
}

// newBlocked builds the guard. hooked adds a refusal hook that runs act.
func newBlocked(t *testing.T, hooked bool, act func(r *http.Request) error) *blocked {
	t.Helper()
	clock := testNow
	budget := ratelimit.New(3, time.Minute, 100)
	budget.Now = func() time.Time { return clock }
	withBudget := func(c *mcpauth.Config) { c.FailedAttempts = budget }

	b := &blocked{budget: budget, clock: &clock}
	if hooked {
		b.world, b.spy = newHookWorld(t, act, withBudget)
		b.spy.budget = budget
		b.spy.budgetKey = "192.0.2.1"
	} else {
		b.world = newWorld(t, withBudget)
	}
	return b
}

// exhaust spends the whole budget of the address with three unknown secrets.
func (b *blocked) exhaust() {
	b.t.Helper()
	for i := range 3 {
		got := b.serve(b.request(b.t.Context(), bearer("tst_"+strings.Repeat("B", 43)), blockedRemote))
		if got.status != http.StatusUnauthorized {
			b.t.Fatalf("attempt %d: status = %d, want 401", i, got.status)
		}
	}
	if ok, _ := b.budget.Peek("192.0.2.1"); ok {
		b.t.Fatal("the budget still allows an attempt after three failures")
	}
}

func TestMiddleware_ABlockedClientCostsNoLookup(t *testing.T) {
	t.Parallel()

	for _, hc := range []struct {
		name   string
		hooked bool
		act    func(r *http.Request) error
	}{
		{name: "no hook"},
		{name: "a hook that returns nil", hooked: true},
		{name: "a hook that fails", hooked: true, act: func(*http.Request) error { return errors.New("audit table is down") }},
		{name: "a hook that panics", hooked: true, act: func(*http.Request) error { panic("hook panic") }},
	} {
		t.Run(hc.name, func(t *testing.T) {
			t.Parallel()
			for _, rc := range []struct {
				name string
				// auth returns the Authorization header to send.
				auth func(w *world) string
			}{
				{name: "a valid token", auth: func(w *world) string {
					secret, _ := w.mint("read", time.Hour)
					return bearer(secret)
				}},
				{name: "an unknown secret", auth: func(*world) string { return bearer("tst_" + strings.Repeat("C", 43)) }},
				{name: "a revoked token", auth: func(w *world) string {
					secret, tok := w.mint("read", time.Hour)
					if err := w.guard.Revoke(w.t.Context(), tok.ID); err != nil {
						w.t.Fatalf("Revoke: %v", err)
					}
					return bearer(secret)
				}},
				{name: "a malformed secret", auth: func(*world) string { return bearer("tst_short") }},
				{name: "no header", auth: func(*world) string { return "" }},
			} {
				t.Run(rc.name, func(t *testing.T) {
					t.Parallel()
					b := newBlocked(t, hc.hooked, hc.act)
					auth := rc.auth(b.world)
					b.exhaust()
					lookups := b.store.lookups
					calls := 0
					if b.spy != nil {
						calls = len(b.spy.calls)
					}

					got := b.serve(b.request(t.Context(), auth, blockedRemote))

					// The answer is the 429 of an empty budget, the same bytes for
					// every request and every hook outcome.
					_, wait := b.budget.Peek("192.0.2.1")
					rec := httptest.NewRecorder()
					api.WriteError(rec, b.request(t.Context(), "", blockedRemote), api.TooManyRequests(wait))
					if got.status != http.StatusTooManyRequests || got.body != rec.Body.String() || fmt.Sprint(got.header) != fmt.Sprint(rec.Header()) {
						t.Errorf("answer = %d %q %v, want %d %q %v", got.status, got.body, got.header, rec.Code, rec.Body.String(), rec.Header())
					}
					if got.header.Get("Retry-After") == "" {
						t.Error("the 429 has no Retry-After")
					}
					if got.header.Get("WWW-Authenticate") != "" {
						t.Errorf("WWW-Authenticate = %q, want none on a 429", got.header.Get("WWW-Authenticate"))
					}
					if n := b.store.lookups - lookups; n != 0 {
						t.Errorf("a blocked request cost %d lookups, want 0", n)
					}
					if len(b.reached) != 0 {
						t.Errorf("a blocked request reached the handler %d times", len(b.reached))
					}
					if b.spy == nil {
						return
					}
					if n := len(b.spy.calls) - calls; n != 1 {
						t.Fatalf("the hook ran %d times for the blocked request, want once", n)
					}
					c := b.spy.calls[calls]
					if c.refusal.Reason != mcpauth.ReasonBlocked || c.refusal.TokenID != "" {
						t.Errorf("refusal = %+v, want reason %q and no token id", c.refusal, mcpauth.ReasonBlocked)
					}
					if strings.Contains(c.dump, "Authorization") {
						t.Errorf("the hook request carries the Authorization header: %q", c.dump)
					}
				})
			}
		})
	}
}

func TestMiddleware_ABlockedClientDoesNotBlockAnotherAddress(t *testing.T) {
	t.Parallel()
	b := newBlocked(t, false, nil)
	secret, _ := b.mint("read", time.Hour)
	b.exhaust()

	if got := b.serve(b.request(t.Context(), bearer(secret), "192.0.2.2:1000")); got.status != http.StatusOK {
		t.Errorf("another address: status = %d, want 200", got.status)
	}
}

func TestMiddleware_ABlockedClientIsServedAgainWhenTheBudgetRefills(t *testing.T) {
	t.Parallel()
	b := newBlocked(t, false, nil)
	secret, tok := b.mint("read", time.Hour)
	b.exhaust()

	_, wait := b.budget.Peek("192.0.2.1")
	if wait <= 0 {
		t.Fatalf("wait = %v, want a positive wait for an empty budget", wait)
	}
	// Blocked requests spend nothing, so they do not push the refill out.
	for range 5 {
		if got := b.serve(b.request(t.Context(), bearer(secret), blockedRemote)); got.status != http.StatusTooManyRequests {
			t.Fatalf("blocked: status = %d, want 429", got.status)
		}
	}
	if _, again := b.budget.Peek("192.0.2.1"); again != wait {
		t.Errorf("wait after blocked requests = %v, want %v, so a blocked request spends nothing", again, wait)
	}

	// One instant before the refill the address is still blocked.
	*b.clock = b.clock.Add(wait - time.Millisecond)
	if got := b.serve(b.request(t.Context(), bearer(secret), blockedRemote)); got.status != http.StatusTooManyRequests {
		t.Fatalf("before the refill: status = %d, want 429", got.status)
	}

	*b.clock = b.clock.Add(time.Millisecond)
	lookups := b.store.lookups
	if got := b.serve(b.request(t.Context(), bearer(secret), blockedRemote)); got.status != http.StatusOK {
		t.Fatalf("after the refill: status = %d, want 200", got.status)
	}
	if n := b.store.lookups - lookups; n != 1 {
		t.Errorf("the request after the refill cost %d lookups, want 1", n)
	}
	if len(b.reached) != 1 || b.reached[0].ID != tok.ID {
		t.Errorf("the handler saw %+v, want the token %s", b.reached, tok.ID)
	}
}

func TestMiddleware_ASuccessSpendsNothingAndAFailureStillDoes(t *testing.T) {
	t.Parallel()
	b := newBlocked(t, false, nil)
	secret, _ := b.mint("read", time.Hour)

	for i := range 10 {
		if got := b.serve(b.request(t.Context(), bearer(secret), blockedRemote)); got.status != http.StatusOK {
			t.Fatalf("success %d: status = %d, want 200", i, got.status)
		}
	}
	if ok, _ := b.budget.Peek("192.0.2.1"); !ok || b.budget.Len() != 0 {
		t.Fatalf("after ten successes: allowed = %v, tracked = %d, want an untouched budget", ok, b.budget.Len())
	}

	b.exhaust()
	// Three failures spent three units, and the lookups were 10 + 3.
	if b.store.lookups != 13 {
		t.Errorf("lookups = %d, want 13", b.store.lookups)
	}
}

// TestMiddleware_RefusalHookOrderHoldsForEveryLookedUpReason pins the order of
// the hook for a token that was looked up: after the lookup, before the budget
// is spent and before the refusal is written.
func TestMiddleware_RefusalHookOrderHoldsForEveryLookedUpReason(t *testing.T) {
	t.Parallel()

	for _, tc := range refusedCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b := newBlocked(t, true, nil)
			secret, id := tc.prepare(b.world)
			rec := httptest.NewRecorder()
			b.spy.rec = rec

			req := b.request(t.Context(), bearer(secret), blockedRemote)
			b.guard.Middleware(http.NotFoundHandler()).ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			if len(b.spy.calls) != 1 {
				t.Fatalf("the hook ran %d times, want once", len(b.spy.calls))
			}
			c := b.spy.calls[0]
			if c.refusal.Reason != tc.reason || c.refusal.TokenID != id {
				t.Errorf("refusal = %+v, want reason %q and id %q", c.refusal, tc.reason, id)
			}
			if c.lookups != 1 {
				t.Errorf("%d lookups had run, want 1, so the hook follows the lookup", c.lookups)
			}
			if c.written != "" {
				t.Errorf("the response already held %s, want nothing", c.written)
			}
			if c.tracked != 0 || !c.budgetLeft {
				t.Errorf("tracked = %d, allowed = %v, want 0 and true, so the hook runs before the budget is spent", c.tracked, c.budgetLeft)
			}
			if got := b.budget.Len(); got != 1 {
				t.Errorf("after the request: %d addresses tracked, want 1", got)
			}
		})
	}
}

// TestMiddleware_ABlockedRequestRunsTheHookBeforeTheRefusalIsWritten pins the
// order for a request that skips the lookup.
func TestMiddleware_ABlockedRequestRunsTheHookBeforeTheRefusalIsWritten(t *testing.T) {
	t.Parallel()
	b := newBlocked(t, true, nil)
	b.exhaust()
	rec := httptest.NewRecorder()
	b.spy.rec = rec
	calls := len(b.spy.calls)

	b.guard.Middleware(http.NotFoundHandler()).ServeHTTP(rec, b.request(t.Context(), "", blockedRemote))

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", rec.Code)
	}
	if len(b.spy.calls) != calls+1 {
		t.Fatalf("the hook ran %d times, want once", len(b.spy.calls)-calls)
	}
	if c := b.spy.calls[calls]; c.written != "" {
		t.Errorf("the response already held %s, want nothing, so the hook runs before the refusal is written", c.written)
	}
}
