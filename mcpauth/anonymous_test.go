// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mcpauth_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/mcpauth"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// anonRemote is a client address in the documentation range.
const anonRemote = "192.0.2.1:1000"

// anon is an anonymous guard whose budgets run on a clock the test moves, so a
// budget never refills unless the test says so.
type anon struct {
	t         *testing.T
	guard     *mcpauth.Anonymous
	perClient *ratelimit.Limiter
	global    *ratelimit.Limiter
	clock     *time.Time
	probe     *probe
}

// newAnon builds a guard with a client budget of three, a global budget of ten
// and the direct setting, then applies opts.
func newAnon(t *testing.T, opts ...func(*mcpauth.AnonymousConfig)) *anon {
	t.Helper()
	clock := testNow
	now := func() time.Time { return clock }
	perClient := ratelimit.New(3, time.Minute, 100)
	perClient.Now = now
	global := ratelimit.New(10, time.Minute, 1)
	global.Now = now

	cfg := mcpauth.AnonymousConfig{
		PerClient:    perClient,
		Global:       global,
		MaxBodyBytes: testMaxBody,
		CallTimeout:  5 * time.Minute,
		Direct:       true,
	}
	for _, o := range opts {
		o(&cfg)
	}
	g, err := mcpauth.NewAnonymous(cfg)
	if err != nil {
		t.Fatalf("NewAnonymous: %v", err)
	}
	return &anon{t: t, guard: g, perClient: perClient, global: global, clock: &clock, probe: &probe{}}
}

// post sends a request with a small JSON body from remote, through the real
// middleware, and returns the recorder.
func (a *anon) post(remote string, header http.Header) *httptest.ResponseRecorder {
	a.t.Helper()
	return a.send(http.MethodPost, remote, header, strings.NewReader(`{}`))
}

func (a *anon) send(method, remote string, header http.Header, body io.Reader) *httptest.ResponseRecorder {
	a.t.Helper()
	req := httptest.NewRequestWithContext(a.t.Context(), method, "/mcp", body)
	req.RemoteAddr = remote
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	rec := httptest.NewRecorder()
	a.guard.Middleware(a.probe).ServeHTTP(rec, req)
	return rec
}

func TestNewAnonymous(t *testing.T) {
	t.Parallel()

	valid := func() mcpauth.AnonymousConfig {
		return mcpauth.AnonymousConfig{
			PerClient:    ratelimit.New(1, time.Minute, 10),
			Global:       ratelimit.New(1, time.Minute, 1),
			MaxBodyBytes: testMaxBody,
			CallTimeout:  time.Second,
			Direct:       true,
		}
	}

	for _, tc := range []struct {
		name   string
		mutate func(*mcpauth.AnonymousConfig)
		ok     bool
	}{
		{name: "direct", mutate: func(*mcpauth.AnonymousConfig) {}, ok: true},
		{name: "a trusted proxy", mutate: func(c *mcpauth.AnonymousConfig) {
			c.Direct = false
			c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
		}, ok: true},
		{name: "an IPv6 trusted proxy", mutate: func(c *mcpauth.AnonymousConfig) {
			c.Direct = false
			c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("fd00::/8")}
		}, ok: true},
		{name: "with origins", mutate: func(c *mcpauth.AnonymousConfig) {
			c.Origins = []string{"https://app.example.com", "http://localhost:5173/"}
		}, ok: true},
		{name: "no trusted proxy and no direct flag", mutate: func(c *mcpauth.AnonymousConfig) { c.Direct = false }},
		{name: "an empty trusted list and no direct flag", mutate: func(c *mcpauth.AnonymousConfig) {
			c.Direct = false
			c.TrustedProxies = []netip.Prefix{}
		}},
		{name: "a trusted proxy and the direct flag", mutate: func(c *mcpauth.AnonymousConfig) {
			c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
		}},
		{name: "a prefix that covers every IPv4 address", mutate: func(c *mcpauth.AnonymousConfig) {
			c.Direct = false
			c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}
		}},
		{name: "a prefix that covers every IPv6 address", mutate: func(c *mcpauth.AnonymousConfig) {
			c.Direct = false
			c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("::/0")}
		}},
		{name: "one good prefix and one that covers all", mutate: func(c *mcpauth.AnonymousConfig) {
			c.Direct = false
			c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("0.0.0.0/0")}
		}},
		{name: "two IPv4 halves that cover every IPv4 address", mutate: func(c *mcpauth.AnonymousConfig) {
			c.Direct = false
			c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/1"), netip.MustParsePrefix("128.0.0.0/1")}
		}},
		{name: "four IPv4 quarters that cover every IPv4 address", mutate: func(c *mcpauth.AnonymousConfig) {
			c.Direct = false
			c.TrustedProxies = []netip.Prefix{
				netip.MustParsePrefix("192.0.0.0/2"), netip.MustParsePrefix("0.0.0.0/2"),
				netip.MustParsePrefix("128.0.0.0/2"), netip.MustParsePrefix("64.0.0.0/2"),
			}
		}},
		{name: "two IPv6 halves that cover every IPv6 address", mutate: func(c *mcpauth.AnonymousConfig) {
			c.Direct = false
			c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("::/1"), netip.MustParsePrefix("8000::/1")}
		}},
		{name: "a half and two quarters that cover every IPv4 address", mutate: func(c *mcpauth.AnonymousConfig) {
			c.Direct = false
			c.TrustedProxies = []netip.Prefix{
				netip.MustParsePrefix("0.0.0.0/1"), netip.MustParsePrefix("128.0.0.0/2"), netip.MustParsePrefix("192.0.0.0/2"),
			}
		}},
		{name: "one IPv4 half and one IPv6 half", mutate: func(c *mcpauth.AnonymousConfig) {
			c.Direct = false
			c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/1"), netip.MustParsePrefix("8000::/1")}
		}, ok: true},
		{name: "two IPv4 quarters with a gap", mutate: func(c *mcpauth.AnonymousConfig) {
			c.Direct = false
			c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/2"), netip.MustParsePrefix("128.0.0.0/1")}
		}, ok: true},
		{name: "the same limiter for both budgets", mutate: func(c *mcpauth.AnonymousConfig) { c.Global = c.PerClient }},
		{name: "the zero prefix", mutate: func(c *mcpauth.AnonymousConfig) {
			c.Direct = false
			c.TrustedProxies = []netip.Prefix{{}}
		}},
		{name: "no client budget", mutate: func(c *mcpauth.AnonymousConfig) { c.PerClient = nil }},
		{name: "no global budget", mutate: func(c *mcpauth.AnonymousConfig) { c.Global = nil }},
		{name: "no body cap", mutate: func(c *mcpauth.AnonymousConfig) { c.MaxBodyBytes = 0 }},
		{name: "negative body cap", mutate: func(c *mcpauth.AnonymousConfig) { c.MaxBodyBytes = -1 }},
		{name: "no call timeout", mutate: func(c *mcpauth.AnonymousConfig) { c.CallTimeout = 0 }},
		{name: "negative call timeout", mutate: func(c *mcpauth.AnonymousConfig) { c.CallTimeout = -time.Second }},
		{name: "origin with a path", mutate: func(c *mcpauth.AnonymousConfig) { c.Origins = []string{"https://example.com/app"} }},
		{name: "origin with a wildcard", mutate: func(c *mcpauth.AnonymousConfig) { c.Origins = []string{"https://*.example.com"} }},
		{name: "origin null", mutate: func(c *mcpauth.AnonymousConfig) { c.Origins = []string{"null"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := valid()
			tc.mutate(&cfg)
			_, err := mcpauth.NewAnonymous(cfg)
			if (err == nil) != tc.ok {
				t.Fatalf("NewAnonymous error = %v, want ok = %v", err, tc.ok)
			}
		})
	}

	t.Run("an origin error never quotes the value", func(t *testing.T) {
		t.Parallel()
		cfg := valid()
		cfg.Origins = []string{"https://user:secret-4711@example.com"}
		_, err := mcpauth.NewAnonymous(cfg)
		if err == nil || strings.Contains(err.Error(), "secret-4711") {
			t.Fatalf("NewAnonymous error = %v, want a refusal without the value", err)
		}
	})

	t.Run("a prefix error never quotes the value", func(t *testing.T) {
		t.Parallel()
		cfg := valid()
		cfg.Direct = false
		cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}
		_, err := mcpauth.NewAnonymous(cfg)
		if err == nil || strings.Contains(err.Error(), "0.0.0.0") {
			t.Fatalf("NewAnonymous error = %v, want a refusal without the value", err)
		}
	})
}

func TestAnonymous_Origin(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		origins []string
		header  http.Header
		want    int
	}{
		{name: "no Origin header", want: http.StatusOK},
		{
			name: "a listed origin", origins: []string{"https://app.example.com"},
			header: http.Header{"Origin": {"https://app.example.com"}}, want: http.StatusOK,
		},
		{
			name: "a listed origin in other case", origins: []string{"https://app.example.com"},
			header: http.Header{"Origin": {"HTTPS://APP.example.com"}}, want: http.StatusOK,
		},
		{
			name: "an unlisted origin", origins: []string{"https://app.example.com"},
			header: http.Header{"Origin": {"https://evil.example.org"}}, want: http.StatusForbidden,
		},
		{
			name: "an origin with an empty list", header: http.Header{"Origin": {"https://app.example.com"}},
			want: http.StatusForbidden,
		},
		{
			name: "null", origins: []string{"https://app.example.com"},
			header: http.Header{"Origin": {"null"}}, want: http.StatusForbidden,
		},
		{
			name: "one listed and one unlisted value", origins: []string{"https://app.example.com"},
			header: http.Header{"Origin": {"https://app.example.com", "https://evil.example.org"}},
			want:   http.StatusForbidden,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a := newAnon(t, func(c *mcpauth.AnonymousConfig) { c.Origins = tc.origins })
			rec := a.post(anonRemote, tc.header)

			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if (tc.want == http.StatusOK) != (a.probe.reached == 1) {
				t.Errorf("handler ran %d times for status %d", a.probe.reached, rec.Code)
			}
			if tc.want == http.StatusForbidden {
				if ok, _ := a.perClient.Peek("192.0.2.1"); !ok || a.perClient.Len() != 0 || a.global.Len() != 0 {
					t.Errorf("a refused origin spent from a budget: client keys %d, global keys %d",
						a.perClient.Len(), a.global.Len())
				}
			}
		})
	}
}

func TestAnonymous_OnlyPostPasses(t *testing.T) {
	t.Parallel()

	for _, method := range []string{
		http.MethodGet, http.MethodHead, http.MethodPut, http.MethodPatch, http.MethodDelete,
		http.MethodOptions, http.MethodTrace, "PROPFIND",
	} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			a := newAnon(t)
			body := &countingBody{r: strings.NewReader(`{}`)}
			rec := a.send(method, anonRemote, nil, body)

			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405", rec.Code)
			}
			if got := rec.Header().Get("Allow"); got != http.MethodPost {
				t.Errorf("Allow = %q, want POST", got)
			}
			if a.probe.reached != 0 {
				t.Errorf("handler ran %d times for a refused method", a.probe.reached)
			}
			if body.reads != 0 || a.perClient.Len() != 0 || a.global.Len() != 0 {
				t.Errorf("a refused method read the body %d times or spent from a budget", body.reads)
			}
		})
	}

	t.Run("POST", func(t *testing.T) {
		t.Parallel()
		a := newAnon(t)
		if rec := a.post(anonRemote, nil); rec.Code != http.StatusOK || a.probe.reached != 1 {
			t.Fatalf("status = %d, handler ran %d times, want 200 and once", rec.Code, a.probe.reached)
		}
	})
}

func TestAnonymous_ClientBudget(t *testing.T) {
	t.Parallel()

	t.Run("an empty budget gives 429 with Retry-After", func(t *testing.T) {
		t.Parallel()
		a := newAnon(t)
		for i := range 3 {
			if rec := a.post(anonRemote, nil); rec.Code != http.StatusOK {
				t.Fatalf("request %d: status = %d, want 200", i+1, rec.Code)
			}
		}
		rec := a.post(anonRemote, nil)

		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("status = %d, want 429", rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "20" {
			t.Errorf("Retry-After = %q, want 20 (three per minute)", got)
		}
		if got := errorCode(t, rec); got != "too_many_requests" {
			t.Errorf("code = %q, want too_many_requests", got)
		}
		if a.probe.reached != 3 {
			t.Errorf("handler ran %d times, want 3", a.probe.reached)
		}
	})

	t.Run("the budget refills", func(t *testing.T) {
		t.Parallel()
		a := newAnon(t)
		for range 4 {
			a.post(anonRemote, nil)
		}
		*a.clock = a.clock.Add(21 * time.Second)
		if rec := a.post(anonRemote, nil); rec.Code != http.StatusOK {
			t.Fatalf("after the refill: status = %d, want 200", rec.Code)
		}
	})

	t.Run("another client keeps its own budget", func(t *testing.T) {
		t.Parallel()
		a := newAnon(t)
		for range 4 {
			a.post(anonRemote, nil)
		}
		if rec := a.post("192.0.2.2:1000", nil); rec.Code != http.StatusOK {
			t.Fatalf("other client: status = %d, want 200", rec.Code)
		}
	})

	t.Run("an IPv6 /64 is one client", func(t *testing.T) {
		t.Parallel()
		a := newAnon(t)
		for i, remote := range []string{
			"[2001:db8:1:2::1]:1000", "[2001:db8:1:2::2]:1000", "[2001:db8:1:2:ffff::3]:1000",
		} {
			if rec := a.post(remote, nil); rec.Code != http.StatusOK {
				t.Fatalf("request %d: status = %d, want 200", i+1, rec.Code)
			}
		}
		if rec := a.post("[2001:db8:1:2::4]:1000", nil); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("fourth address of the /64: status = %d, want 429", rec.Code)
		}
		if rec := a.post("[2001:db8:1:3::1]:1000", nil); rec.Code != http.StatusOK {
			t.Fatalf("next /64: status = %d, want 200", rec.Code)
		}
	})
}

func TestAnonymous_GlobalBudget(t *testing.T) {
	t.Parallel()

	withGlobal := func(burst int) func(*mcpauth.AnonymousConfig) {
		return func(c *mcpauth.AnonymousConfig) {
			g := ratelimit.New(burst, time.Minute, 1)
			g.Now = func() time.Time { return testNow }
			c.Global = g
		}
	}

	t.Run("an empty global budget gives 429 with Retry-After", func(t *testing.T) {
		t.Parallel()
		a := newAnon(t, withGlobal(2))
		for i, remote := range []string{"192.0.2.1:1", "192.0.2.2:1"} {
			if rec := a.post(remote, nil); rec.Code != http.StatusOK {
				t.Fatalf("request %d: status = %d, want 200", i+1, rec.Code)
			}
		}
		rec := a.post("192.0.2.3:1", nil)

		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("status = %d, want 429", rec.Code)
		}
		if got := rec.Header().Get("Retry-After"); got != "30" {
			t.Errorf("Retry-After = %q, want 30 (two per minute)", got)
		}
		if a.probe.reached != 2 {
			t.Errorf("handler ran %d times, want 2", a.probe.reached)
		}
	})

	t.Run("a client over its own budget never drains the global one", func(t *testing.T) {
		t.Parallel()
		a := newAnon(t, withGlobal(4))
		for range 3 {
			a.post(anonRemote, nil)
		}
		// The client is empty now. Ten more of its requests must not touch the
		// global budget, which has one unit left.
		for range 10 {
			if rec := a.post(anonRemote, nil); rec.Code != http.StatusTooManyRequests {
				t.Fatalf("client over its budget: status = %d, want 429", rec.Code)
			}
		}
		if rec := a.post("192.0.2.2:1000", nil); rec.Code != http.StatusOK {
			t.Fatalf("other client: status = %d, want 200, the global budget was drained", rec.Code)
		}
	})
}

func TestAnonymous_ClientAddress(t *testing.T) {
	t.Parallel()

	forwarded := func(client string) http.Header { return http.Header{"X-Forwarded-For": {client}} }

	t.Run("behind a trusted proxy the forwarded client is the key", func(t *testing.T) {
		t.Parallel()
		a := newAnon(t, func(c *mcpauth.AnonymousConfig) {
			c.Direct = false
			c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
		})
		proxy := "10.0.0.1:1000"
		for range 3 {
			a.post(proxy, forwarded("198.51.100.7"))
		}
		if rec := a.post(proxy, forwarded("198.51.100.7")); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("same forwarded client: status = %d, want 429", rec.Code)
		}
		if rec := a.post(proxy, forwarded("198.51.100.8")); rec.Code != http.StatusOK {
			t.Fatalf("other forwarded client: status = %d, want 200, the proxy is not the key", rec.Code)
		}
	})

	t.Run("a peer outside the trusted list cannot pick its key", func(t *testing.T) {
		t.Parallel()
		a := newAnon(t, func(c *mcpauth.AnonymousConfig) {
			c.Direct = false
			c.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
		})
		for i := range 3 {
			a.post(anonRemote, forwarded("198.51.100."+string(rune('1'+i))))
		}
		if rec := a.post(anonRemote, forwarded("198.51.100.99")); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("a forged header: status = %d, want 429, the key is the peer", rec.Code)
		}
	})

	t.Run("direct ignores X-Forwarded-For", func(t *testing.T) {
		t.Parallel()
		a := newAnon(t)
		for i := range 3 {
			a.post(anonRemote, forwarded("198.51.100."+string(rune('1'+i))))
		}
		if rec := a.post(anonRemote, forwarded("198.51.100.99")); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("a forged header: status = %d, want 429, the key is the peer", rec.Code)
		}
	})
}

func TestAnonymous_RefusalsReadNoBody(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		method string
		header http.Header
		// exhaust spends the budget the case refuses on.
		exhaust func(a *anon)
		want    int
	}{
		{
			name: "a forbidden origin", method: http.MethodPost, header: http.Header{"Origin": {"https://evil.example.org"}},
			want: http.StatusForbidden,
		},
		{name: "a method that is not POST", method: http.MethodPut, want: http.StatusMethodNotAllowed},
		{
			name: "an empty client budget", method: http.MethodPost, want: http.StatusTooManyRequests,
			exhaust: func(a *anon) {
				for range 3 {
					a.post(anonRemote, nil)
				}
			},
		},
		{
			name: "an empty global budget", method: http.MethodPost, want: http.StatusTooManyRequests,
			exhaust: func(a *anon) {
				for range 10 {
					a.global.Take("global")
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a := newAnon(t)
			if tc.exhaust != nil {
				tc.exhaust(a)
			}
			before := a.probe.reached
			body := &countingBody{r: strings.NewReader(`{}`)}
			rec := a.send(tc.method, anonRemote, tc.header, body)

			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if body.reads != 0 {
				t.Errorf("the guard read the body %d times before it let the request through", body.reads)
			}
			if a.probe.reached != before {
				t.Errorf("handler ran for a refused request")
			}
		})
	}
}

func TestAnonymous_CallDeadline(t *testing.T) {
	t.Parallel()

	a := newAnon(t, func(c *mcpauth.AnonymousConfig) { c.CallTimeout = 90 * time.Second })
	before := time.Now()
	ctx := make(chan struct{}, 1)
	var handlerCtx interface{ Err() error }
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deadline, ok := r.Context().Deadline()
		if !ok {
			t.Error("the handler got no deadline")
		}
		if got := deadline.Sub(before); got < 89*time.Second || got > 91*time.Second {
			t.Errorf("deadline is %v after the request, want about 90s", got)
		}
		handlerCtx = r.Context()
		ctx <- struct{}{}
		w.WriteHeader(http.StatusOK)
	})
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", strings.NewReader(`{}`))
	req.RemoteAddr = anonRemote
	a.guard.Middleware(next).ServeHTTP(httptest.NewRecorder(), req)

	select {
	case <-ctx:
	default:
		t.Fatal("the handler did not run")
	}
	if handlerCtx.Err() == nil {
		t.Error("the call context is still live after the handler returned")
	}
	if _, ok := req.Context().Deadline(); ok {
		t.Error("the deadline leaked into the caller's request")
	}
}

func TestAnonymous_NoTokenNeeded(t *testing.T) {
	t.Parallel()

	a := newAnon(t)
	header := http.Header{"Authorization": {"Bearer not-a-secret"}}
	if rec := a.post(anonRemote, header); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: the anonymous guard reads no token", rec.Code)
	}
}
