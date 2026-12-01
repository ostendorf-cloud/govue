// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mcpauth_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/mcpauth"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// hookCall is what the refusal hook saw, copied at call time.
type hookCall struct {
	refusal mcpauth.Refusal
	req     *http.Request
	// dump is the request as bytes, taken inside the hook.
	dump string
	// lookups is how many store lookups had run when the hook was called.
	lookups int
	// written names what the response already held when the hook was called,
	// and is empty while nothing was written. It is set only when the spy has
	// a recorder.
	written string
	// tracked is how many addresses the failed attempt budget tracked, and
	// budgetLeft whether the budget of the key still allowed an attempt, when
	// the hook was called. Both are set only when the spy has a budget.
	tracked     int
	budgetLeft  bool
	deadline    time.Time
	hasDeadline bool
	ctxErr      error
	ctxValue    any
}

// spy is a refusal hook that records every call and then runs act.
type spy struct {
	t       *testing.T
	mu      sync.Mutex
	calls   []hookCall
	act     func(r *http.Request) error
	lookups func() int
	// rec is the recorder of the request in flight, when a test sets one. The
	// hook runs on the goroutine of the request, so it may read it.
	rec *httptest.ResponseRecorder
	// budget is the failed attempt budget of the guard, and budgetKey the key
	// the test sends from. Peek and Len spend nothing, so the hook may read it.
	budget    *ratelimit.Limiter
	budgetKey string
}

// written reports what rec holds. Nothing is written while the status is the
// default 200, the body and the headers are empty and nothing was flushed.
func written(rec *httptest.ResponseRecorder) string {
	switch {
	case rec.Code != http.StatusOK:
		return fmt.Sprintf("status %d", rec.Code)
	case rec.Body.Len() > 0:
		return "a body"
	case len(rec.Header()) > 0:
		return "headers"
	case rec.Flushed:
		return "a flush"
	}
	return ""
}

type spyKey struct{}

func (s *spy) hook(r *http.Request, f mcpauth.Refusal) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	dump, err := httputil.DumpRequest(r, true)
	if err != nil {
		s.t.Errorf("dump the hook request: %v", err)
	}
	c := hookCall{
		refusal:  f,
		req:      r,
		dump:     string(dump),
		ctxErr:   r.Context().Err(),
		ctxValue: r.Context().Value(spyKey{}),
	}
	c.deadline, c.hasDeadline = r.Context().Deadline()
	if s.lookups != nil {
		c.lookups = s.lookups()
	}
	if s.rec != nil {
		c.written = written(s.rec)
	}
	if s.budget != nil {
		c.tracked = s.budget.Len()
		c.budgetLeft, _ = s.budget.Peek(s.budgetKey)
	}
	s.calls = append(s.calls, c)
	if s.act != nil {
		return s.act(r)
	}
	return nil
}

// newHookWorld is a world whose guard reports to a spy. act is what the hook
// does after it recorded the call.
func newHookWorld(t *testing.T, act func(r *http.Request) error, opts ...option) (*world, *spy) {
	t.Helper()
	s := &spy{t: t, act: act}
	var w *world
	s.lookups = func() int { return w.store.lookups }
	w = newWorld(t, append([]option{func(c *mcpauth.Config) { c.OnRefusal = s.hook }}, opts...)...)
	return w, s
}

// request builds a request to the endpoint.
func (w *world) request(ctx context.Context, authorization, remote string) *http.Request {
	w.t.Helper()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mcp?x=1", strings.NewReader(`{"secret":"body"}`))
	req.RemoteAddr = remote
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	return req
}

// serve sends req through the middleware over a handler that records the token.
func (w *world) serve(req *http.Request) answer {
	w.t.Helper()
	next := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if tok, ok := mcpauth.FromContext(r.Context()); ok {
			w.reached = append(w.reached, tok)
		}
		rw.WriteHeader(http.StatusOK)
	})
	rec := httptest.NewRecorder()
	w.guard.Middleware(next).ServeHTTP(rec, req)
	return answer{status: rec.Code, body: rec.Body.String(), header: rec.Header()}
}

// refusedCase is a token the guard refuses after the lookup.
type refusedCase struct {
	name string
	// prepare stores what the case needs and returns the secret to present
	// and the id the hook may name.
	prepare func(w *world) (secret, id string)
	reason  mcpauth.RefusalReason
}

func refusedCases() []refusedCase {
	return []refusedCase{
		{
			name:   "unknown",
			reason: mcpauth.ReasonUnknown,
			prepare: func(*world) (string, string) {
				return "tst_" + strings.Repeat("A", 43), ""
			},
		},
		{
			name:   "revoked",
			reason: mcpauth.ReasonRevoked,
			prepare: func(w *world) (string, string) {
				secret, tok := w.mint("write", time.Hour)
				if err := w.guard.Revoke(w.t.Context(), tok.ID); err != nil {
					w.t.Fatalf("Revoke: %v", err)
				}
				return secret, tok.ID
			},
		},
		{
			name:   "expired",
			reason: mcpauth.ReasonExpired,
			prepare: func(w *world) (string, string) {
				secret, tok, err := w.mintAt(24 * time.Hour)
				if err != nil {
					w.t.Fatalf("mint expired: %v", err)
				}
				return secret, tok.ID
			},
		},
		{
			name:   "revoked and expired",
			reason: mcpauth.ReasonRevoked,
			prepare: func(w *world) (string, string) {
				secret, tok, err := w.mintAt(24 * time.Hour)
				if err != nil {
					w.t.Fatalf("mint expired: %v", err)
				}
				if err := w.guard.Revoke(w.t.Context(), tok.ID); err != nil {
					w.t.Fatalf("Revoke: %v", err)
				}
				return secret, tok.ID
			},
		},
	}
}

func TestMiddleware_RefusalHookReceivesTheReason(t *testing.T) {
	t.Parallel()

	for _, tc := range refusedCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, s := newHookWorld(t, nil)
			secret, id := tc.prepare(w)

			got := w.serve(w.request(t.Context(), bearer(secret), "192.0.2.1:1000"))
			if got.status != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", got.status)
			}
			if len(s.calls) != 1 {
				t.Fatalf("the hook ran %d times, want once", len(s.calls))
			}
			c := s.calls[0]
			if c.refusal.Reason != tc.reason {
				t.Errorf("reason = %q, want %q", c.refusal.Reason, tc.reason)
			}
			if c.refusal.TokenID != id {
				t.Errorf("token id = %q, want %q", c.refusal.TokenID, id)
			}
			if c.req.Method != http.MethodPost || c.req.URL.Path != "/mcp" || c.req.RemoteAddr != "192.0.2.1:1000" {
				t.Errorf("request = %s %s from %s, want the request of the client", c.req.Method, c.req.URL.Path, c.req.RemoteAddr)
			}
			if len(w.reached) != 0 {
				t.Errorf("a refused request reached the handler %d times", len(w.reached))
			}
		})
	}
}

func TestMiddleware_RefusalHookIsNotCalledWhereNoTokenWasJudged(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		// run sends one request and returns its status.
		run  func(w *world) int
		want int
	}{
		{name: "no header", want: http.StatusUnauthorized, run: func(w *world) int {
			return w.serve(w.request(w.t.Context(), "", "192.0.2.1:1000")).status
		}},
		{name: "another scheme", want: http.StatusUnauthorized, run: func(w *world) int {
			return w.serve(w.request(w.t.Context(), "Basic dXNlcjpwYXNz", "192.0.2.1:1000")).status
		}},
		{name: "bearer without a token", want: http.StatusUnauthorized, run: func(w *world) int {
			return w.serve(w.request(w.t.Context(), "Bearer ", "192.0.2.1:1000")).status
		}},
		{name: "malformed", want: http.StatusUnauthorized, run: func(w *world) int {
			return w.serve(w.request(w.t.Context(), bearer("tst_short"), "192.0.2.1:1000")).status
		}},
		{name: "wrong prefix", want: http.StatusUnauthorized, run: func(w *world) int {
			secret, _ := w.mint("read", time.Hour)
			return w.serve(w.request(w.t.Context(), bearer("xyz_"+secret[len("tst_"):]), "192.0.2.1:1000")).status
		}},
		{name: "a second Authorization header", want: http.StatusUnauthorized, run: func(w *world) int {
			secret, _ := w.mint("read", time.Hour)
			req := w.request(w.t.Context(), bearer(secret), "192.0.2.1:1000")
			req.Header.Add("Authorization", bearer(secret))
			return w.serve(req).status
		}},
		{name: "a store fault", want: http.StatusUnauthorized, run: func(w *world) int {
			secret, _ := w.mint("read", time.Hour)
			w.store.lookupErr = errors.New("connection refused")
			return w.serve(w.request(w.t.Context(), bearer(secret), "192.0.2.1:1000")).status
		}},
		{name: "a row without an owner", want: http.StatusUnauthorized, run: func(w *world) int {
			secret, tok := w.mint("read", time.Hour)
			row := w.store.rows[tok.ID]
			row.Owner = ""
			w.store.rows[tok.ID] = row
			return w.serve(w.request(w.t.Context(), bearer(secret), "192.0.2.1:1000")).status
		}},
		{name: "a usable token", want: http.StatusOK, run: func(w *world) int {
			secret, _ := w.mint("read", time.Hour)
			return w.serve(w.request(w.t.Context(), bearer(secret), "192.0.2.1:1000")).status
		}},
		{name: "an origin that is not listed", want: http.StatusForbidden, run: func(w *world) int {
			req := w.request(w.t.Context(), bearer("tst_"+strings.Repeat("A", 43)), "192.0.2.1:1000")
			req.Header.Set("Origin", "https://evil.example")
			return w.serve(req).status
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w, s := newHookWorld(t, nil)
			if got := tc.run(w); got != tc.want {
				t.Fatalf("status = %d, want %d", got, tc.want)
			}
			if len(s.calls) != 0 {
				t.Errorf("the hook ran %d times, want never: %+v", len(s.calls), s.calls[0].refusal)
			}
		})
	}
}

// TestMiddleware_RefusalHookNeverChangesTheAnswer pins that every hook
// behaviour gives the answer of a guard without a hook, for every reason.
func TestMiddleware_RefusalHookNeverChangesTheAnswer(t *testing.T) {
	t.Parallel()

	const panicText = "panic-text-7731"

	for _, hc := range []struct {
		name string
		// hooked is false for the guard with no hook, the baseline.
		hooked bool
		act    func(r *http.Request) error
		// wantLog must appear in the log. An empty value means the log stays empty.
		wantLog string
	}{
		{name: "no hook"},
		{name: "a hook that returns nil", hooked: true},
		{name: "a hook that fails", hooked: true, wantLog: "audit table is down", act: func(*http.Request) error {
			return errors.New("audit table is down")
		}},
		{name: "a hook that panics with a string", hooked: true, wantLog: "panic=string", act: func(*http.Request) error {
			panic(panicText)
		}},
		{name: "a hook that panics with an error", hooked: true, wantLog: "panic=*errors.errorString", act: func(*http.Request) error {
			panic(errors.New(panicText))
		}},
		{name: "a hook that panics with the abort sentinel", hooked: true, wantLog: "panic=", act: func(*http.Request) error {
			panic(http.ErrAbortHandler)
		}},
		{name: "a hook that panics with nil", hooked: true, wantLog: "panic=", act: func(*http.Request) error {
			panic(nil)
		}},
		{name: "a hook that edits its request", hooked: true, act: func(r *http.Request) error {
			r.Header.Set("X-Hook", "1")
			r.Header.Del("User-Agent")
			r.URL.Path = "/changed"
			return nil
		}},
	} {
		t.Run(hc.name, func(t *testing.T) {
			t.Parallel()
			for _, rc := range refusedCases() {
				t.Run(rc.name, func(t *testing.T) {
					t.Parallel()
					base := newWorld(t)
					baseSecret, _ := rc.prepare(base)
					want := base.serve(base.request(t.Context(), bearer(baseSecret), "192.0.2.1:1000"))
					if want.status != http.StatusUnauthorized || want.header.Get("WWW-Authenticate") != "Bearer" {
						t.Fatalf("baseline: status = %d, WWW-Authenticate = %q", want.status, want.header.Get("WWW-Authenticate"))
					}

					var w *world
					var s *spy
					if hc.hooked {
						w, s = newHookWorld(t, hc.act)
					} else {
						w = newWorld(t)
					}
					secret, _ := rc.prepare(w)
					got := w.serve(w.request(t.Context(), bearer(secret), "192.0.2.1:1000"))

					if got.status != want.status || got.body != want.body || fmt.Sprint(got.header) != fmt.Sprint(want.header) {
						t.Errorf("answer = %d %q %v, want %d %q %v", got.status, got.body, got.header, want.status, want.body, want.header)
					}
					if hc.hooked && len(s.calls) != 1 {
						t.Errorf("the hook ran %d times, want once", len(s.calls))
					}
					log := w.log.String()
					if hc.wantLog == "" && log != "" {
						t.Errorf("log = %q, want it empty", log)
					}
					if hc.wantLog != "" && !strings.Contains(log, hc.wantLog) {
						t.Errorf("log = %q, want it to hold %q", log, hc.wantLog)
					}
					if strings.Contains(log, panicText) {
						t.Errorf("the log holds the value of the panic: %q", log)
					}
				})
			}
		})
	}
}

func TestMiddleware_RefusalHookRunsAfterTheLookupBeforeTheBudgetAndBeforeTheRefusalIsWritten(t *testing.T) {
	t.Parallel()
	// The budget is three per address, on a fixed clock so it never refills.
	// The fourth and fifth refusals are 429.
	budget := ratelimit.New(3, time.Minute, 100)
	budget.Now = func() time.Time { return testNow }
	w, s := newHookWorld(t, nil, func(c *mcpauth.Config) { c.FailedAttempts = budget })
	s.budget = budget
	s.budgetKey = "192.0.2.1"

	want := []int{401, 401, 401, 429, 429}
	for i, status := range want {
		rec := httptest.NewRecorder()
		s.rec = rec
		req := w.request(t.Context(), bearer("tst_"+strings.Repeat("B", 43)), "192.0.2.1:1000")
		w.guard.Middleware(http.NotFoundHandler()).ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("attempt %d: status = %d, want %d", i, rec.Code, status)
		}
	}
	if len(s.calls) != len(want) {
		t.Fatalf("the hook ran %d times, want %d, also once the budget is empty", len(s.calls), len(want))
	}
	for i, c := range s.calls {
		// The first three attempts are looked up and refused as unknown, so the
		// hook follows the lookup. The last two come from an address with an empty
		// budget and are blocked, so no further lookup runs for them.
		wantLookups, wantReason := i+1, mcpauth.ReasonUnknown
		if want[i] == http.StatusTooManyRequests {
			wantLookups, wantReason = 3, mcpauth.ReasonBlocked
		}
		if c.lookups != wantLookups {
			t.Errorf("call %d (%d): %d lookups had run, want %d, so the hook follows the lookup and a blocked request adds none", i, want[i], c.lookups, wantLookups)
		}
		if c.refusal.Reason != wantReason || c.refusal.TokenID != "" {
			t.Errorf("call %d (%d): refusal = %+v, want reason %q and no token id", i, want[i], c.refusal, wantReason)
		}
		if c.written != "" {
			t.Errorf("call %d (%d): the response already held %s, want nothing, so the hook runs before the refusal is written", i, want[i], c.written)
		}
		// Take spends the budget of this attempt. At hook time only the i
		// earlier attempts are spent, so the last attempt that is still
		// allowed sees a budget that allows it, and the first blocked request
		// sees none.
		if wantLeft := i < 3; c.budgetLeft != wantLeft {
			t.Errorf("call %d (%d): the budget allowed another attempt = %v, want %v, so the hook runs before the budget is spent", i, want[i], c.budgetLeft, wantLeft)
		}
	}
	// Take creates the bucket of an address on its first attempt, so a hook
	// that ran before it sees no tracked address.
	if got := s.calls[0].tracked; got != 0 {
		t.Errorf("first call: %d addresses tracked, want 0, so the hook runs before the budget is spent", got)
	}
	if got := budget.Len(); got != 1 {
		t.Errorf("after the requests: %d addresses tracked, want 1", got)
	}
}

func TestMiddleware_RefusalHookContext(t *testing.T) {
	t.Parallel()
	w, s := newHookWorld(t, nil)
	secret, tok := w.mint("read", time.Hour)
	if err := w.guard.Revoke(t.Context(), tok.ID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}

	// The client has gone before the guard answers.
	ctx, cancel := context.WithCancel(context.WithValue(t.Context(), spyKey{}, "request-7"))
	cancel()
	w.serve(w.request(ctx, bearer(secret), "192.0.2.9:1000"))

	if len(s.calls) != 1 {
		t.Fatalf("the hook ran %d times, want once", len(s.calls))
	}
	c := s.calls[0]
	if c.ctxErr != nil {
		t.Errorf("hook context error = %v, want none: a cancelled client must not lose the record", c.ctxErr)
	}
	if c.ctxValue != "request-7" {
		t.Errorf("hook context value = %v, want the value of the request", c.ctxValue)
	}
	if !c.hasDeadline || time.Until(c.deadline) <= 0 || time.Until(c.deadline) > 2*time.Second {
		t.Errorf("hook deadline = %v (set %v), want one within two seconds", c.deadline, c.hasDeadline)
	}
}

func TestMiddleware_RefusalHookNeverSeesTheSecretOrItsHash(t *testing.T) {
	t.Parallel()

	for _, rc := range refusedCases() {
		t.Run(rc.name, func(t *testing.T) {
			t.Parallel()
			w, s := newHookWorld(t, nil)
			secret, _ := rc.prepare(w)
			sum := sha256.Sum256([]byte(secret))
			needles := map[string]string{
				"secret":                secret,
				"secret without prefix": secret[len("tst_"):],
				"hash raw":              string(sum[:]),
				"hash hex":              hex.EncodeToString(sum[:]),
				"hash base64":           base64.StdEncoding.EncodeToString(sum[:]),
				"hash base64 raw":       base64.RawStdEncoding.EncodeToString(sum[:]),
				"hash base64 url":       base64.URLEncoding.EncodeToString(sum[:]),
				"hash base64 raw url":   base64.RawURLEncoding.EncodeToString(sum[:]),
			}

			// The client puts the secret in every header that could carry it.
			req := w.request(t.Context(), bearer(secret), "192.0.2.1:1000")
			req.Header.Set("Proxy-Authorization", bearer(secret))
			req.Header["authorization"] = []string{bearer(secret)}
			before := req.Header.Clone()
			w.serve(req)

			if len(s.calls) != 1 {
				t.Fatalf("the hook ran %d times, want once", len(s.calls))
			}
			c := s.calls[0]
			seen := strings.Join([]string{
				c.dump,
				fmt.Sprintf("%+v", c.refusal),
				fmt.Sprintf("%v", c.req.Header),
				c.req.URL.String(),
				c.req.RequestURI,
				c.req.Host,
				c.req.RemoteAddr,
				c.req.Pattern,
			}, "\n")
			for name, needle := range needles {
				if strings.Contains(seen, needle) {
					t.Errorf("the hook saw the %s", name)
				}
			}
			for name := range c.req.Header {
				if strings.EqualFold(name, "Authorization") || strings.EqualFold(name, "Proxy-Authorization") {
					t.Errorf("the hook request carries the header %q", name)
				}
			}
			if c.req.Body != http.NoBody {
				t.Errorf("the hook request carries a body")
			}
			if !reflect.DeepEqual(req.Header, before) {
				t.Errorf("the guard changed the headers of the original request: %v, want %v", req.Header, before)
			}
		})
	}
}

func TestMiddleware_RefusalHookCannotChangeTheOriginalRequest(t *testing.T) {
	t.Parallel()
	w, _ := newHookWorld(t, func(r *http.Request) error {
		r.Header.Set("X-Hook", "1")
		r.Header.Del("User-Agent")
		r.URL.Path = "/changed"
		return nil
	})

	req := w.request(t.Context(), bearer("tst_"+strings.Repeat("A", 43)), "192.0.2.1:1000")
	req.Header.Set("User-Agent", "agent/1")
	before := req.Header.Clone()
	w.serve(req)

	if !reflect.DeepEqual(req.Header, before) || req.URL.Path != "/mcp" {
		t.Errorf("the original request is %v %s, want it unchanged: %v /mcp", req.Header, req.URL.Path, before)
	}
}

func TestMiddleware_NoHookLeavesTheGuardAsItWas(t *testing.T) {
	t.Parallel()

	for _, rc := range refusedCases() {
		t.Run(rc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, func(c *mcpauth.Config) { c.FailedAttempts = ratelimit.New(1, time.Minute, 100) })
			secret, _ := rc.prepare(w)

			// One failure is within the budget and answers 401, the next gives 429,
			// and nothing is logged for a token that is only refused.
			first := w.serve(w.request(t.Context(), bearer(secret), "192.0.2.1:1000"))
			second := w.serve(w.request(t.Context(), bearer(secret), "192.0.2.1:1000"))
			if first.status != http.StatusUnauthorized || second.status != http.StatusTooManyRequests {
				t.Errorf("statuses = %d, %d, want 401, 429", first.status, second.status)
			}
			if w.log.Len() != 0 {
				t.Errorf("log = %q, want it empty", w.log.String())
			}
		})
	}
}
