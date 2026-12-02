// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mcpauth_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/mcpauth"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// fakeStore is a product's token table in memory. It keeps the hash next to
// the token like a column, and it can fail a lookup on demand.
type fakeStore struct {
	mu         sync.Mutex
	rows       map[string]mcpauth.Token // by id
	hashes     map[string]string        // hash to id
	lookupErr  error
	createErr  error
	nextID     int
	lastHash   []byte
	lookups    int
	revokeErr  error
	revokedAts []time.Time
}

func newFakeStore() *fakeStore {
	return &fakeStore{rows: map[string]mcpauth.Token{}, hashes: map[string]string{}}
}

func (s *fakeStore) Create(_ context.Context, t mcpauth.Token, hash []byte) (mcpauth.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.createErr != nil {
		return mcpauth.Token{}, s.createErr
	}
	s.nextID++
	t.ID = fmt.Sprintf("tok-%d", s.nextID)
	s.rows[t.ID] = t
	s.hashes[string(hash)] = t.ID
	s.lastHash = hash
	return t, nil
}

func (s *fakeStore) FindByHash(_ context.Context, hash []byte) (mcpauth.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lookups++
	if s.lookupErr != nil {
		return mcpauth.Token{}, s.lookupErr
	}
	id, ok := s.hashes[string(hash)]
	if !ok {
		return mcpauth.Token{}, mcpauth.ErrNotFound
	}
	return s.rows[id], nil
}

func (s *fakeStore) Revoke(_ context.Context, id string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revokeErr != nil {
		return s.revokeErr
	}
	t, ok := s.rows[id]
	if !ok || t.RevokedAt != nil {
		return mcpauth.ErrNotFound
	}
	t.RevokedAt = &at
	s.rows[id] = t
	s.revokedAts = append(s.revokedAts, at)
	return nil
}

var testNow = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// testMaxBody is the body cap of the test guards, small enough to cross.
const testMaxBody = 64

// world is a guard over a fake store with a fixed clock and a log buffer.
type world struct {
	t     *testing.T
	store *fakeStore
	guard *mcpauth.Guard
	log   *bytes.Buffer
	// reached records the token the handler behind the guard saw.
	reached []mcpauth.Token
}

type option func(*mcpauth.Config)

func newWorld(t *testing.T, opts ...option) *world {
	t.Helper()
	w := &world{t: t, store: newFakeStore(), log: &bytes.Buffer{}}
	cfg := mcpauth.Config{
		Store:          w.store,
		Logger:         slog.New(slog.NewTextHandler(w.log, nil)),
		Prefix:         "tst_",
		FailedAttempts: ratelimit.New(3, time.Minute, 100),
		MaxBodyBytes:   testMaxBody,
		Now:            func() time.Time { return testNow },
	}
	for _, o := range opts {
		o(&cfg)
	}
	g, err := mcpauth.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	w.guard = g
	return w
}

// mint stores a token and returns its secret.
func (w *world) mint(scope mcpauth.Scope, lifetime time.Duration) (string, mcpauth.Token) {
	w.t.Helper()
	secret, tok, err := w.guard.Mint(w.t.Context(), mcpauth.Token{Owner: "user-1", Name: "agent", Scope: scope}, lifetime)
	if err != nil {
		w.t.Fatalf("Mint: %v", err)
	}
	return secret, tok
}

type answer struct {
	status int
	body   string
	header http.Header
}

// do sends a request through the real chain: the middleware over a handler
// that records the token it was given.
func (w *world) do(authorization string, extra http.Header, remote string) answer {
	w.t.Helper()
	next := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if tok, ok := mcpauth.FromContext(r.Context()); ok {
			w.reached = append(w.reached, tok)
		}
		rw.WriteHeader(http.StatusOK)
	})
	req := httptest.NewRequestWithContext(w.t.Context(), http.MethodPost, "/mcp", strings.NewReader(`{}`))
	if remote != "" {
		req.RemoteAddr = remote
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	for k, vs := range extra {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	rec := httptest.NewRecorder()
	w.guard.Middleware(next).ServeHTTP(rec, req)
	return answer{status: rec.Code, body: rec.Body.String(), header: rec.Header()}
}

func bearer(secret string) string { return "Bearer " + secret }

func TestNew(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	limiter := ratelimit.New(1, time.Minute, 10)
	valid := func() mcpauth.Config {
		return mcpauth.Config{
			Store: newFakeStore(), Logger: logger, Prefix: "tst_", FailedAttempts: limiter, MaxBodyBytes: testMaxBody,
		}
	}

	for _, tc := range []struct {
		name   string
		mutate func(*mcpauth.Config)
		ok     bool
	}{
		{name: "valid", mutate: func(*mcpauth.Config) {}, ok: true},
		{name: "with origins", mutate: func(c *mcpauth.Config) {
			c.Origins = []string{"https://app.example.com", "http://localhost:5173/"}
		}, ok: true},
		{name: "no store", mutate: func(c *mcpauth.Config) { c.Store = nil }},
		{name: "no logger", mutate: func(c *mcpauth.Config) { c.Logger = nil }},
		{name: "no failed attempt limit", mutate: func(c *mcpauth.Config) { c.FailedAttempts = nil }},
		{name: "no body cap", mutate: func(c *mcpauth.Config) { c.MaxBodyBytes = 0 }},
		{name: "negative body cap", mutate: func(c *mcpauth.Config) { c.MaxBodyBytes = -1 }},
		{name: "no prefix", mutate: func(c *mcpauth.Config) { c.Prefix = "" }},
		{name: "prefix with a space", mutate: func(c *mcpauth.Config) { c.Prefix = "a b_" }},
		{name: "prefix too long", mutate: func(c *mcpauth.Config) { c.Prefix = strings.Repeat("a", 17) }},
		{name: "origin with a path", mutate: func(c *mcpauth.Config) { c.Origins = []string{"https://example.com/app"} }},
		{name: "origin with a wildcard", mutate: func(c *mcpauth.Config) { c.Origins = []string{"https://*.example.com"} }},
		{name: "origin null", mutate: func(c *mcpauth.Config) { c.Origins = []string{"null"} }},
		{name: "origin empty", mutate: func(c *mcpauth.Config) { c.Origins = []string{""} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := valid()
			tc.mutate(&cfg)
			_, err := mcpauth.New(cfg)
			if (err == nil) != tc.ok {
				t.Fatalf("New error = %v, want ok = %v", err, tc.ok)
			}
		})
	}

	t.Run("an origin error never quotes the value", func(t *testing.T) {
		t.Parallel()
		cfg := valid()
		cfg.Origins = []string{"https://user:secret-4711@example.com"}
		_, err := mcpauth.New(cfg)
		if err == nil || strings.Contains(err.Error(), "secret-4711") {
			t.Fatalf("New error = %v, want a refusal without the value", err)
		}
	})
}

func TestGuard_Mint(t *testing.T) {
	t.Parallel()

	t.Run("stores the hash and never the secret", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		secret, tok := w.mint("read", 24*time.Hour)

		if !strings.HasPrefix(secret, "tst_") || len(secret) != len("tst_")+43 {
			t.Errorf("secret %q is not the prefix and 43 base64url characters", secret)
		}
		sum := sha256.Sum256([]byte(secret))
		if !bytes.Equal(w.store.lastHash, sum[:]) {
			t.Errorf("the store got %x, want the SHA-256 of the secret", w.store.lastHash)
		}
		for id, row := range w.store.rows {
			if strings.Contains(fmt.Sprintf("%+v", row), secret) {
				t.Errorf("row %s holds the secret", id)
			}
		}
		if tok.ID == "" || tok.Owner != "user-1" || tok.Scope != "read" || tok.Name != "agent" {
			t.Errorf("stored token = %+v", tok)
		}
		if want := testNow.Add(24 * time.Hour); !tok.ExpiresAt.Equal(want) {
			t.Errorf("ExpiresAt = %v, want %v", tok.ExpiresAt, want)
		}
	})

	t.Run("two mints differ", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		a, _ := w.mint("read", time.Hour)
		b, _ := w.mint("read", time.Hour)
		if a == b {
			t.Fatal("two mints returned the same secret")
		}
	})

	t.Run("ignores an id, a creation time and a revocation of the template", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		at := testNow
		_, tok, err := w.guard.Mint(t.Context(), mcpauth.Token{
			ID: "forged", Owner: "user-1", Scope: "read", RevokedAt: &at, CreatedAt: at,
		}, time.Hour)
		if err != nil {
			t.Fatalf("Mint: %v", err)
		}
		if tok.ID == "forged" || tok.RevokedAt != nil || !tok.CreatedAt.IsZero() {
			t.Errorf("stored token = %+v, want the template's id, revocation and creation time dropped", tok)
		}
	})

	for _, tc := range []struct {
		name     string
		token    mcpauth.Token
		lifetime time.Duration
	}{
		{name: "no owner", token: mcpauth.Token{Scope: "read"}, lifetime: time.Hour},
		{name: "no scope", token: mcpauth.Token{Owner: "user-1"}, lifetime: time.Hour},
		{name: "no lifetime", token: mcpauth.Token{Owner: "user-1", Scope: "read"}},
		{name: "a negative lifetime", token: mcpauth.Token{Owner: "user-1", Scope: "read"}, lifetime: -time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			if _, _, err := w.guard.Mint(t.Context(), tc.token, tc.lifetime); !errors.Is(err, mcpauth.ErrInvalid) {
				t.Fatalf("Mint error = %v, want ErrInvalid", err)
			}
			if len(w.store.rows) != 0 {
				t.Errorf("a refused mint stored %d rows", len(w.store.rows))
			}
		})
	}

	t.Run("a store failure is wrapped and returns no secret", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		boom := errors.New("disk full")
		w.store.createErr = boom
		secret, _, err := w.guard.Mint(t.Context(), mcpauth.Token{Owner: "user-1", Scope: "read"}, time.Hour)
		if !errors.Is(err, boom) || secret != "" {
			t.Fatalf("Mint = %q, %v, want no secret and the store error", secret, err)
		}
	})
}

func TestMiddleware_OneAnswerForEveryFailure(t *testing.T) {
	t.Parallel()
	w := newWorld(t)

	revoked, revokedTok := w.mint("write", time.Hour)
	if err := w.guard.Revoke(t.Context(), revokedTok.ID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	expired, _, err := w.mintAt(24 * time.Hour)
	if err != nil {
		t.Fatalf("mint expired: %v", err)
	}
	live, _ := w.mint("write", time.Hour)

	otherPrefix := "xyz_" + live[len("tst_"):]

	cases := []struct {
		name  string
		auth  string
		extra http.Header
	}{
		{name: "no header"},
		{name: "another scheme", auth: "Basic dXNlcjpwYXNz"},
		{name: "bearer without a token", auth: "Bearer "},
		{name: "malformed", auth: bearer("tst_short")},
		{name: "unknown", auth: bearer("tst_" + strings.Repeat("A", 43))},
		{name: "revoked", auth: bearer(revoked)},
		{name: "expired", auth: bearer(expired)},
		{name: "wrong prefix", auth: bearer(otherPrefix)},
		{name: "a second Authorization header", auth: bearer(live), extra: http.Header{"Authorization": {bearer(live)}}},
	}

	var first *answer
	for i, tc := range cases {
		// A fresh remote address per case keeps the failed attempt budget out of it.
		got := w.do(tc.auth, tc.extra, fmt.Sprintf("192.0.2.%d:1000", i+1))
		if got.status != http.StatusUnauthorized {
			t.Fatalf("%s: status = %d, want 401", tc.name, got.status)
		}
		if got.header.Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("%s: WWW-Authenticate = %q", tc.name, got.header.Get("WWW-Authenticate"))
		}
		if first == nil {
			first = &got
			continue
		}
		if got.body != first.body || got.header.Get("Content-Type") != first.header.Get("Content-Type") {
			t.Errorf("%s: answer %q differs from the first %q", tc.name, got.body, first.body)
		}
	}
	if len(w.reached) != 0 {
		t.Errorf("a refused request reached the handler %d times", len(w.reached))
	}
}

// mintAt mints a token through a guard whose clock is two days behind, so a
// short lifetime gives a token that is already expired at the world's clock.
func (w *world) mintAt(lifetime time.Duration) (string, mcpauth.Token, error) {
	early, err := mcpauth.New(mcpauth.Config{
		Store: w.store, Logger: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), Prefix: "tst_",
		FailedAttempts: ratelimit.New(1, time.Minute, 1), MaxBodyBytes: testMaxBody,
		Now: func() time.Time { return testNow.Add(-48 * time.Hour) },
	})
	if err != nil {
		return "", mcpauth.Token{}, err
	}
	return early.Mint(w.t.Context(), mcpauth.Token{Owner: "user-1", Scope: "read"}, lifetime)
}

func TestMiddleware_AValidTokenReachesTheHandler(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	secret, tok := w.mint("read", time.Hour)

	got := w.do(bearer(secret), nil, "")
	if got.status != http.StatusOK {
		t.Fatalf("status = %d, want 200", got.status)
	}
	if len(w.reached) != 1 || w.reached[0].ID != tok.ID || w.reached[0].Owner != "user-1" {
		t.Fatalf("handler saw %+v, want the token %s", w.reached, tok.ID)
	}

	t.Run("a lower case scheme", func(t *testing.T) {
		if got := w.do("bearer "+secret, nil, ""); got.status != http.StatusOK {
			t.Errorf("status = %d, want 200", got.status)
		}
	})
}

func TestFromContext_WithoutTheMiddleware(t *testing.T) {
	t.Parallel()
	if _, ok := mcpauth.FromContext(t.Context()); ok {
		t.Fatal("FromContext reported a token on a bare context")
	}
}

func TestMiddleware_FailedAttemptsAreLimitedPerClientAddress(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	secret, _ := w.mint("read", time.Hour)

	for i := range 3 {
		if got := w.do(bearer("tst_"+strings.Repeat("B", 43)), nil, "192.0.2.1:1000"); got.status != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want 401", i, got.status)
		}
	}

	got := w.do(bearer("tst_"+strings.Repeat("B", 43)), nil, "192.0.2.1:1000")
	if got.status != http.StatusTooManyRequests || got.header.Get("Retry-After") == "" {
		t.Fatalf("over the budget: status = %d, Retry-After = %q, want 429 with Retry-After",
			got.status, got.header.Get("Retry-After"))
	}

	// An address with an empty budget is refused before the lookup, a valid
	// token included. The wait ends when the budget refills, see
	// TestMiddleware_ABlockedClientCostsNoLookup.
	lookups := w.store.lookups
	if got := w.do(bearer(secret), nil, "192.0.2.1:1000"); got.status != http.StatusTooManyRequests {
		t.Errorf("a valid token after the limit: status = %d, want 429", got.status)
	}
	if w.store.lookups != lookups {
		t.Errorf("a blocked address cost %d lookups, want 0", w.store.lookups-lookups)
	}
	// Another address has its own budget.
	if got := w.do(bearer("tst_"+strings.Repeat("B", 43)), nil, "192.0.2.2:1000"); got.status != http.StatusUnauthorized {
		t.Errorf("another address: status = %d, want 401", got.status)
	}
}

func TestMiddleware_Origin(t *testing.T) {
	t.Parallel()

	allowed := func(c *mcpauth.Config) { c.Origins = []string{"https://app.example.com", "http://localhost:5173"} }

	for _, tc := range []struct {
		name    string
		opts    []option
		origins []string
		want    int
	}{
		{name: "no Origin header", opts: []option{allowed}, want: http.StatusOK},
		{name: "a listed origin", opts: []option{allowed}, origins: []string{"https://app.example.com"}, want: http.StatusOK},
		{name: "a listed origin in other case", opts: []option{allowed}, origins: []string{"HTTPS://App.Example.com"}, want: http.StatusOK},
		{name: "a listed origin with a port", opts: []option{allowed}, origins: []string{"http://localhost:5173"}, want: http.StatusOK},
		{name: "an unlisted origin", opts: []option{allowed}, origins: []string{"https://evil.example"}, want: http.StatusForbidden},
		{name: "a listed host on another scheme", opts: []option{allowed}, origins: []string{"http://app.example.com"}, want: http.StatusForbidden},
		{name: "a listed host on another port", opts: []option{allowed}, origins: []string{"https://app.example.com:8443"}, want: http.StatusForbidden},
		{name: "a subdomain of a listed origin", opts: []option{allowed}, origins: []string{"https://x.app.example.com"}, want: http.StatusForbidden},
		{name: "null", opts: []option{allowed}, origins: []string{"null"}, want: http.StatusForbidden},
		{name: "an empty value", opts: []option{allowed}, origins: []string{""}, want: http.StatusForbidden},
		{name: "a value with a path", opts: []option{allowed}, origins: []string{"https://app.example.com/x"}, want: http.StatusForbidden},
		{name: "two values, one unlisted", opts: []option{allowed}, origins: []string{"https://app.example.com", "https://evil.example"}, want: http.StatusForbidden},
		{name: "no list, any origin", origins: []string{"https://app.example.com"}, want: http.StatusForbidden},
		{name: "no list, no header", want: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, tc.opts...)
			secret, _ := w.mint("read", time.Hour)
			extra := http.Header{"Origin": tc.origins}
			if got := w.do(bearer(secret), extra, ""); got.status != tc.want {
				t.Fatalf("status = %d, want %d", got.status, tc.want)
			}
		})
	}

	t.Run("a refused origin spends nothing and never looks a token up", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t, allowed)
		for range 10 {
			w.do(bearer("tst_"+strings.Repeat("C", 43)), http.Header{"Origin": {"https://evil.example"}}, "192.0.2.1:1000")
		}
		if w.store.lookups != 0 {
			t.Errorf("lookups = %d, want 0", w.store.lookups)
		}
		// The budget of three is untouched: the next failure is a 401, not a 429.
		if got := w.do(bearer("tst_"+strings.Repeat("C", 43)), nil, "192.0.2.1:1000"); got.status != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", got.status)
		}
	})
}

func TestMiddleware_CallsAreLimitedPerToken(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(c *mcpauth.Config) { c.Calls = ratelimit.New(2, time.Minute, 100) })
	first, _ := w.mint("read", time.Hour)
	second, _ := w.mint("read", time.Hour)

	for i := range 2 {
		if got := w.do(bearer(first), nil, ""); got.status != http.StatusOK {
			t.Fatalf("call %d: status = %d, want 200", i, got.status)
		}
	}
	got := w.do(bearer(first), nil, "")
	if got.status != http.StatusTooManyRequests || got.header.Get("Retry-After") == "" {
		t.Fatalf("over the budget: status = %d, Retry-After = %q, want 429 with Retry-After",
			got.status, got.header.Get("Retry-After"))
	}
	if got := w.do(bearer(second), nil, ""); got.status != http.StatusOK {
		t.Errorf("another token: status = %d, want 200", got.status)
	}
	if len(w.reached) != 3 {
		t.Errorf("the handler ran %d times, want 3", len(w.reached))
	}
}

func TestMiddleware_ALookupFaultIsOneAnswerAndLogsNoSecret(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	secret, _ := w.mint("read", time.Hour)
	w.store.lookupErr = errors.New("connection refused")

	got := w.do(bearer(secret), nil, "")
	if got.status != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", got.status)
	}
	if !strings.Contains(w.log.String(), "connection refused") {
		t.Errorf("the fault is not logged: %q", w.log.String())
	}
	if strings.Contains(w.log.String(), secret) || strings.Contains(w.log.String(), secret[len("tst_"):]) {
		t.Errorf("the log holds the secret: %q", w.log.String())
	}

	// An unknown token is not a fault and is not logged.
	w.log.Reset()
	w.store.lookupErr = nil
	w.do(bearer("tst_"+strings.Repeat("D", 43)), nil, "192.0.2.9:1000")
	if w.log.Len() != 0 {
		t.Errorf("an unknown token was logged: %q", w.log.String())
	}
}

func TestMiddleware_AStoreRowWithoutIDOrOwnerIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	secret, tok := w.mint("read", time.Hour)

	row := w.store.rows[tok.ID]
	row.Owner = ""
	w.store.rows[tok.ID] = row

	if got := w.do(bearer(secret), nil, ""); got.status != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", got.status)
	}
}

func TestGuard_Revoke(t *testing.T) {
	t.Parallel()

	t.Run("a revoked token no longer authenticates", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		secret, tok := w.mint("read", time.Hour)
		if got := w.do(bearer(secret), nil, ""); got.status != http.StatusOK {
			t.Fatalf("before: status = %d, want 200", got.status)
		}
		if err := w.guard.Revoke(t.Context(), tok.ID); err != nil {
			t.Fatalf("Revoke: %v", err)
		}
		if got := w.do(bearer(secret), nil, ""); got.status != http.StatusUnauthorized {
			t.Fatalf("after: status = %d, want 401", got.status)
		}
		if len(w.store.revokedAts) != 1 || !w.store.revokedAts[0].Equal(testNow) {
			t.Errorf("revoked at %v, want the guard clock %v", w.store.revokedAts, testNow)
		}
	})

	t.Run("an unknown id and a second revoke are ErrNotFound", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		_, tok := w.mint("read", time.Hour)
		if err := w.guard.Revoke(t.Context(), "nope"); !errors.Is(err, mcpauth.ErrNotFound) {
			t.Errorf("unknown id: error = %v, want ErrNotFound", err)
		}
		if err := w.guard.Revoke(t.Context(), tok.ID); err != nil {
			t.Fatalf("Revoke: %v", err)
		}
		if err := w.guard.Revoke(t.Context(), tok.ID); !errors.Is(err, mcpauth.ErrNotFound) {
			t.Errorf("second revoke: error = %v, want ErrNotFound", err)
		}
	})

	t.Run("a store failure is wrapped", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t)
		boom := errors.New("disk full")
		w.store.revokeErr = boom
		if err := w.guard.Revoke(t.Context(), "tok-1"); !errors.Is(err, boom) {
			t.Errorf("error = %v, want the store error", err)
		}
	})
}

func TestGuard_Allows(t *testing.T) {
	t.Parallel()

	writeCoversRead := func(c *mcpauth.Config) {
		c.Covers = func(held, need mcpauth.Scope) bool { return held == "write" || held == need }
	}

	for _, tc := range []struct {
		name string
		opts []option
		held mcpauth.Scope
		need mcpauth.Scope
		want bool
	}{
		{name: "equal scopes", held: "read", need: "read", want: true},
		{name: "another scope", held: "read", need: "write"},
		{name: "default is no hierarchy", held: "write", need: "read"},
		{name: "an empty need", held: "read", need: ""},
		{name: "an empty need and an empty scope", held: "", need: ""},
		{name: "custom rule, write covers read", opts: []option{writeCoversRead}, held: "write", need: "read", want: true},
		{name: "custom rule, read does not cover write", opts: []option{writeCoversRead}, held: "read", need: "write"},
		{name: "custom rule never allows an empty need", opts: []option{writeCoversRead}, held: "write", need: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, tc.opts...)
			if got := w.guard.Allows(mcpauth.Token{Scope: tc.held}, tc.need); got != tc.want {
				t.Errorf("Allows(%q, %q) = %v, want %v", tc.held, tc.need, got, tc.want)
			}
		})
	}
}

func TestToken_Usable(t *testing.T) {
	t.Parallel()
	earlier := testNow.Add(-time.Hour)

	for _, tc := range []struct {
		name  string
		token mcpauth.Token
		want  bool
	}{
		{name: "before its expiry", token: mcpauth.Token{ExpiresAt: testNow.Add(time.Hour)}, want: true},
		{name: "at its expiry", token: mcpauth.Token{ExpiresAt: testNow}},
		{name: "after its expiry", token: mcpauth.Token{ExpiresAt: earlier}},
		{name: "revoked before its expiry", token: mcpauth.Token{ExpiresAt: testNow.Add(time.Hour), RevokedAt: &earlier}},
		{name: "zero value", token: mcpauth.Token{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.token.Usable(testNow); got != tc.want {
				t.Errorf("Usable = %v, want %v", got, tc.want)
			}
		})
	}
}

// recorder is a product's audit table. Its writes land in a pending list the
// fake transaction commits or drops, as a database does.
type recorder struct {
	pending []mcpauth.AuditEntry
	err     error
}

func (r *recorder) Record(_ context.Context, e mcpauth.AuditEntry) error {
	if r.err != nil {
		return r.err
	}
	r.pending = append(r.pending, e)
	return nil
}

func TestAudit(t *testing.T) {
	t.Parallel()
	tok := mcpauth.Token{ID: "tok-7", Owner: "user-1", Scope: "write"}

	t.Run("names the token, the owner, the action and the subject", func(t *testing.T) {
		t.Parallel()
		rec := &recorder{}
		if err := mcpauth.Audit(rec, tok)(t.Context(), "create_edge", "edge-1"); err != nil {
			t.Fatalf("hook: %v", err)
		}
		want := mcpauth.AuditEntry{TokenID: "tok-7", Owner: "user-1", Action: "create_edge", Subject: "edge-1"}
		if len(rec.pending) != 1 || rec.pending[0] != want {
			t.Fatalf("entries = %+v, want [%+v]", rec.pending, want)
		}
	})

	t.Run("hands the recorder's error back unchanged, so the change rolls back", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("audit table is down")
		rec := &recorder{err: boom}
		if err := mcpauth.Audit(rec, tok)(t.Context(), "create_edge", "edge-1"); err != boom { //nolint:errorlint // the contract is the same error, not a wrapped one
			t.Fatalf("hook error = %v, want the recorder's own error", err)
		}
	})

	t.Run("a change inside a transaction rolls back when the hook fails", func(t *testing.T) {
		t.Parallel()
		// The product's change: write the row, then call the hook, in one
		// transaction. A failed hook returns an error and nothing commits.
		change := func(rows *[]string, rec *recorder) error {
			staged := append([]string(nil), *rows...)
			staged = append(staged, "edge-1")
			if err := mcpauth.Audit(rec, tok)(t.Context(), "create_edge", "edge-1"); err != nil {
				return err
			}
			*rows = staged
			return nil
		}

		var rows []string
		if err := change(&rows, &recorder{err: errors.New("down")}); err == nil || len(rows) != 0 {
			t.Fatalf("failed audit: error = %v, rows = %v, want an error and no row", err, rows)
		}
		if err := change(&rows, &recorder{}); err != nil || len(rows) != 1 {
			t.Fatalf("good audit: error = %v, rows = %v, want one row", err, rows)
		}
	})

	t.Run("a token with no id or no owner is refused and nothing is recorded", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name  string
			token mcpauth.Token
		}{
			{name: "zero token", token: mcpauth.Token{}},
			{name: "no id", token: mcpauth.Token{Owner: "user-1"}},
			{name: "no owner", token: mcpauth.Token{ID: "tok-7"}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				rec := &recorder{}
				err := mcpauth.Audit(rec, tc.token)(t.Context(), "create_edge", "edge-1")
				if !errors.Is(err, mcpauth.ErrInvalid) {
					t.Fatalf("hook error = %v, want ErrInvalid", err)
				}
				if len(rec.pending) != 0 {
					t.Fatalf("entries = %+v, want none", rec.pending)
				}
			})
		}
	})

	t.Run("a guard wired without a recorder refuses every change", func(t *testing.T) {
		t.Parallel()
		if err := mcpauth.Audit(nil, tok)(t.Context(), "create_edge", "edge-1"); err == nil {
			t.Fatal("hook with no recorder returned nil, want an error")
		}
	})
}
