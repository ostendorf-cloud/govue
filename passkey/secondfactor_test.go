// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package passkey_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/accounttest"
	"github.com/ostendorf-cloud/govue/logging"
	"github.com/ostendorf-cloud/govue/passkey"
	"github.com/ostendorf-cloud/govue/passkey/passkeytest"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

const (
	sfLogin    = "carol@example.test"
	sfPassword = "fake-example-password-four"
)

// recordingPending is the memory pending store that remembers the record of
// the last Put.
type recordingPending struct {
	*account.MemoryPendingStore

	mu   sync.Mutex
	last account.PendingLogin
	puts int
}

func (s *recordingPending) Put(ctx context.Context, key string, p account.PendingLogin) error {
	s.mu.Lock()
	s.last, s.puts = p, s.puts+1
	s.mu.Unlock()

	return s.MemoryPendingStore.Put(ctx, key, p)
}

func (s *recordingPending) lastPut() (account.PendingLogin, int) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.last, s.puts
}

// lockedBuffer is a log sink that is safe for concurrent writes.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// sfFixture is a relying party whose second step is a real account.Handlers,
// with one account that has a passkey, and its password step.
type sfFixture struct {
	*rp

	accounts *account.Handlers
	pending  *recordingPending
	limiter  *ratelimit.Limiter
	logs     *lockedBuffer
	logger   *slog.Logger
	id       account.Identity
	key      *authenticator

	// secrets are the cookie values the test saw, which no log and no answer
	// body may carry.
	secrets []string
}

func newSF(t *testing.T) *sfFixture {
	t.Helper()
	ctx := context.Background()
	f := &sfFixture{logs: &lockedBuffer{}}
	f.logger = slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	now := func() time.Time { return f.now() }

	memory, err := account.NewMemoryPendingStore(account.MemoryPendingConfig{Now: now})
	if err != nil {
		t.Fatal(err)
	}
	f.pending = &recordingPending{MemoryPendingStore: memory}
	f.limiter = ratelimit.New(1, time.Hour, 100)
	f.limiter.Now = now

	hasher, err := account.NewHasher(account.HasherConfig{})
	if err != nil {
		t.Fatal(err)
	}
	service, err := account.NewService(account.ServiceConfig{
		Store: accounttest.NewMemoryStore(accounttest.MemoryConfig{}), Hasher: hasher, Issuer: "Example",
		EndSessions: func(context.Context, string) error { return nil },
		Pending:     f.pending,
		HasPasskey: func(ctx context.Context, accountID string) (bool, error) {
			creds, err := f.store.Credentials(ctx, accountID)
			return len(creds) > 0, err
		},
		Logger: f.logger,
		Now:    now,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.accounts, err = account.NewHandlers(account.HandlerConfig{
		Service: service,
		StartSession: func(context.Context, http.ResponseWriter, *http.Request, account.Identity) error {
			t.Error("the account handlers started a session")
			return nil
		},
		EndSession:      func(context.Context, http.ResponseWriter, *http.Request) error { return nil },
		CurrentIdentity: func(*http.Request) (account.Identity, bool, error) { return account.Identity{}, false, nil },
		AccountLimiter:  f.limiter,
	})
	if err != nil {
		t.Fatal(err)
	}

	f.rp = newRP(t, func(c *passkey.Config) {
		c.SecondStep = f.accounts
		// Longer than the pending login, so an expired pending login is
		// refused by its own expiry and not by the challenge's.
		c.ChallengeTTL = passkey.MaxChallengeTTL
	})

	f.id, _, err = service.SignUp(ctx, sfLogin, sfPassword)
	if err != nil {
		t.Fatal(err)
	}
	f.store.PutAccount(f.id)
	f.as(f.id)
	f.key = newAuthenticator(t)
	f.mustRegister(f.key)
	f.key.Count = 1

	return f
}

// send posts one same origin JSON request with the cookies and the logger.
func (f *sfFixture) send(h http.Handler, body any, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	f.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		f.t.Fatal(err)
	}
	ctx := logging.NewContext(context.Background(), f.logger)
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	for _, c := range cookies {
		if c != nil {
			r.AddCookie(c)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Value != "" {
			f.secrets = append(f.secrets, c.Value)
		}
	}
	return w
}

// cookieOf returns the cookie name the answer sets, or nil.
func cookieOf(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// passwordStep runs the password step and returns the pending cookie.
func (f *sfFixture) passwordStep() *http.Cookie {
	f.t.Helper()
	w := f.send(f.accounts.LoginPassword(), map[string]string{"login": sfLogin, "password": sfPassword})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"passkey":true`) {
		f.t.Fatalf("password step: %d %s", w.Code, w.Body)
	}
	c := cookieOf(w, account.PendingCookieName)
	if c == nil || c.Value == "" {
		f.t.Fatal("password step set no pending cookie")
	}
	return c
}

// begin runs SecondFactorBegin with the pending cookie and returns the body,
// the challenge cookie and the fresh pending cookie.
func (f *sfFixture) begin(pending *http.Cookie) (body []byte, challenge, fresh *http.Cookie) {
	f.t.Helper()
	w := f.send(f.h.SecondFactorBegin(), map[string]any{}, pending)
	if w.Code != http.StatusOK {
		f.t.Fatalf("second factor begin: %d %s", w.Code, w.Body)
	}
	fresh = cookieOf(w, account.PendingCookieName)
	if fresh == nil || fresh.Value == "" || fresh.Value == pending.Value {
		f.t.Fatalf("begin pending cookie = %+v, want a fresh one", fresh)
	}
	return w.Body.Bytes(), challengeCookie(f.t, w), fresh
}

// finish posts the credential to SecondFactorFinish.
func (f *sfFixture) finish(challenge *http.Cookie, credential json.RawMessage, pending *http.Cookie) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.send(f.h.SecondFactorFinish(), map[string]any{"credential": credential}, challenge, pending)
}

// wantRefused fails the test unless w is the one refusal of a passkey login.
func wantRefused(t *testing.T, name string, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusUnauthorized || strings.TrimSpace(w.Body.String()) != wantRefusedLogin {
		t.Fatalf("%s: %d %s, want 401 %s", name, w.Code, w.Body, wantRefusedLogin)
	}
}

// wantPendingCleared fails the test unless w clears the pending cookie.
func wantPendingCleared(t *testing.T, name string, w *httptest.ResponseRecorder) {
	t.Helper()
	if c := cookieOf(w, account.PendingCookieName); c == nil || c.Value != "" || c.MaxAge >= 0 {
		t.Fatalf("%s: pending cookie = %+v, want it cleared", name, c)
	}
}

// wantNoSecretShown fails the test if a log line or a body holds a cookie
// value the test saw.
func (f *sfFixture) wantNoSecretShown(bodies ...*httptest.ResponseRecorder) {
	f.t.Helper()
	logs := f.logs.String()
	for _, s := range f.secrets {
		if strings.Contains(logs, s) {
			f.t.Fatal("the log carries a cookie value")
		}
		for _, w := range bodies {
			if strings.Contains(w.Body.String(), s) {
				f.t.Fatal("an answer body carries a cookie value")
			}
		}
	}
}

func TestSecondFactor(t *testing.T) {
	f := newSF(t)

	body, challenge, pending := f.begin(f.passwordStep())
	o := parseOptions(t, body)
	if o.PublicKey.UserVerification != "required" || o.PublicKey.RPID != testRPID ||
		len(o.PublicKey.AllowCredentials) != 1 || o.PublicKey.AllowCredentials[0].ID != b64.EncodeToString(f.key.CredentialID) {
		t.Fatalf("second factor options: %s", body)
	}
	if challenge.Name != passkey.ChallengeCookieName {
		t.Fatalf("challenge cookie %q, want %q", challenge.Name, passkey.ChallengeCookieName)
	}

	f.advance(time.Minute)
	f.key.Count = 2
	w := f.finish(challenge, f.key.get(body), pending)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"login":"`+sfLogin+`"}` {
		t.Fatalf("second factor finish: %d %s", w.Code, w.Body)
	}
	if got := f.startedSessions(); len(got) != 1 || got[0] != f.id {
		t.Fatalf("sessions started: %+v, want %+v", got, f.id)
	}
	wantPendingCleared(t, "finish", w)
	if c := cookieOf(w, passkey.ChallengeCookieName); c == nil || c.MaxAge >= 0 {
		t.Fatalf("challenge cookie = %+v, want it cleared", c)
	}
	creds, _ := f.store.Credentials(context.Background(), f.id.ID)
	if creds[0].SignCount != 2 || creds[0].LastUsedAt.IsZero() {
		t.Fatalf("after the second factor: %+v", creds[0])
	}

	// The pending login is used up.
	again := f.send(f.h.SecondFactorBegin(), map[string]any{}, pending)
	wantRefused(t, "begin after finish", again)
	wantPendingCleared(t, "begin after finish", again)
	f.wantNoSecretShown(w, again)
}

func TestSecondFactorWithoutSecondStep(t *testing.T) {
	p := newRP(t)
	for name, h := range map[string]http.Handler{"begin": p.h.SecondFactorBegin(), "finish": p.h.SecondFactorFinish()} {
		w := p.post(h, nil, map[string]any{})
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s: %d %s, want 404", name, w.Code, w.Body)
		}
	}
}

func TestSecondFactorBeginRefusals(t *testing.T) {
	t.Run("no pending cookie", func(t *testing.T) {
		f := newSF(t)
		w := f.send(f.h.SecondFactorBegin(), map[string]any{})
		wantRefused(t, "no cookie", w)
		if cookieOf(w, passkey.ChallengeCookieName) != nil {
			t.Fatal("a refused begin set a challenge cookie")
		}
	})

	t.Run("a replayed pending cookie", func(t *testing.T) {
		f := newSF(t)
		first := f.passwordStep()
		_, _, fresh := f.begin(first)

		w := f.send(f.h.SecondFactorBegin(), map[string]any{}, first)
		wantRefused(t, "replayed", w)
		wantPendingCleared(t, "replayed", w)

		// The replay ended the pending login only for the token it used.
		f.begin(fresh)
	})

	t.Run("an account without a passkey", func(t *testing.T) {
		f := newSF(t)
		pending := f.passwordStep()
		if err := f.store.DeleteCredential(context.Background(), f.id.ID, f.key.CredentialID, false); err != nil {
			t.Fatal(err)
		}
		w := f.send(f.h.SecondFactorBegin(), map[string]any{}, pending)
		wantRefused(t, "no passkey", w)
	})
}

func TestSecondFactorFinishRefusals(t *testing.T) {
	t.Run("a wrong assertion costs one attempt and puts the record back", func(t *testing.T) {
		f := newSF(t)
		body, challenge, pending := f.begin(f.passwordStep())
		held, _ := f.pending.lastPut()

		wrong := f.key.clone()
		wrong.Flags &^= passkeytest.FlagUserVerified
		w := f.finish(challenge, wrong.get(body), pending)
		wantRefused(t, "no user verification", w)

		back, _ := f.pending.lastPut()
		if back.AttemptsLeft != held.AttemptsLeft-1 || !back.ExpiresAt.Equal(held.ExpiresAt) || back.AccountID != f.id.ID {
			t.Fatalf("put back %+v, want %+v with one attempt fewer", back, held)
		}
		next := cookieOf(w, account.PendingCookieName)
		if next == nil || next.Value == "" || next.Value == pending.Value {
			t.Fatalf("pending cookie = %+v, want a fresh one", next)
		}
		if len(f.startedSessions()) != 0 {
			t.Fatal("a wrong assertion started a session")
		}

		// The put back record finishes with the right passkey.
		body, challenge, pending = f.begin(next)
		f.key.Count = 2
		if w := f.finish(challenge, f.key.get(body), pending); w.Code != http.StatusOK {
			t.Fatalf("after one wrong assertion: %d %s", w.Code, w.Body)
		}
		f.wantNoSecretShown(w)
	})

	t.Run("wrong assertions end the login after the last attempt", func(t *testing.T) {
		f := newSF(t)
		pending := f.passwordStep()
		var last *httptest.ResponseRecorder
		for attempt := 1; attempt <= account.PendingAttempts; attempt++ {
			body, challenge, fresh := f.begin(pending)
			last = f.finish(challenge, json.RawMessage(`{"id":"x"}`), fresh)
			wantRefused(t, "malformed credential", last)
			_ = body
			pending = cookieOf(last, account.PendingCookieName)
		}
		wantPendingCleared(t, "last attempt", last)
		f.wantNoSecretShown(last)
	})

	t.Run("an expired pending login", func(t *testing.T) {
		f := newSF(t)
		body, challenge, pending := f.begin(f.passwordStep())
		f.advance(account.PendingLifetime)
		f.key.Count = 2

		w := f.finish(challenge, f.key.get(body), pending)
		wantRefused(t, "expired", w)
		wantPendingCleared(t, "expired", w)
		if len(f.startedSessions()) != 0 {
			t.Fatal("an expired pending login started a session")
		}
	})

	t.Run("a replayed challenge", func(t *testing.T) {
		f := newSF(t)
		body, challenge, pending := f.begin(f.passwordStep())
		f.key.Count = 2
		assertion := f.key.get(body)
		if w := f.finish(challenge, assertion, pending); w.Code != http.StatusOK {
			t.Fatalf("first finish: %d %s", w.Code, w.Body)
		}

		w := f.finish(challenge, assertion, pending)
		wantRefused(t, "replayed challenge", w)
		if len(f.startedSessions()) != 1 {
			t.Fatal("a replayed challenge started a second session")
		}
	})

	t.Run("a passkey of another account never completes", func(t *testing.T) {
		f := newSF(t)
		f.as(bob)
		other := newAuthenticator(t)
		f.mustRegister(other)
		f.as(f.id)

		pending := f.passwordStep()
		for attempt := 1; attempt <= account.PendingAttempts; attempt++ {
			body, challenge, fresh := f.begin(pending)
			other.Count++
			w := f.finish(challenge, other.get(body), fresh)
			wantRefused(t, "another account's passkey", w)
			pending = cookieOf(w, account.PendingCookieName)
		}
		if len(f.startedSessions()) != 0 {
			t.Fatal("another account's passkey started a session")
		}
		creds, _ := f.store.Credentials(context.Background(), bob.ID)
		if !creds[0].LastUsedAt.IsZero() {
			t.Fatal("a refused second factor updated another account's passkey")
		}
	})

	t.Run("a discoverable or a registration challenge never completes", func(t *testing.T) {
		f := newSF(t)
		pending := f.passwordStep()

		loginBody, loginChallenge := f.rp.begin(f.h.LoginBegin())
		f.key.Count = 2
		w := f.finish(loginChallenge, f.key.get(loginBody), pending)
		wantRefused(t, "discoverable challenge", w)

		regBody, regChallenge := f.rp.begin(f.h.RegisterBegin())
		w = f.finish(regChallenge, newAuthenticator(t).create(regBody), pending)
		wantRefused(t, "registration challenge", w)

		if len(f.startedSessions()) != 0 {
			t.Fatal("another ceremony's challenge started a session")
		}
		// Neither touched the pending login: it is still whole.
		if _, puts := f.pending.lastPut(); puts != 1 {
			t.Fatalf("pending puts = %d, want only the password step's", puts)
		}
		body, challenge, fresh := f.begin(pending)
		f.key.Count = 3
		if w := f.finish(challenge, f.key.get(body), fresh); w.Code != http.StatusOK {
			t.Fatalf("after the other challenges: %d %s", w.Code, w.Body)
		}
	})

	t.Run("the old finish handlers refuse a second factor challenge", func(t *testing.T) {
		f := newSF(t)
		body, challenge, _ := f.begin(f.passwordStep())
		f.key.Count = 2
		w := f.send(f.h.LoginFinish(), map[string]any{"credential": f.key.get(body)}, challenge)
		wantRefused(t, "login finish", w)

		// An attestation over the second factor challenge, for the account's
		// own user handle, so only the ceremony tells it apart.
		body, challenge, _ = f.begin(f.passwordStep())
		creds, err := f.store.Credentials(context.Background(), f.id.ID)
		if err != nil || len(creds) == 0 {
			t.Fatalf("credentials: %v", err)
		}
		reg, err := json.Marshal(map[string]any{"public_key": map[string]any{
			"challenge": parseOptions(t, body).PublicKey.Challenge,
			"user":      map[string]any{"id": b64.EncodeToString(creds[0].UserHandle)},
		}})
		if err != nil {
			t.Fatal(err)
		}
		w = f.send(f.h.RegisterFinish(), map[string]any{"credential": newAuthenticator(t).create(reg)}, challenge)
		if w.Code != http.StatusBadRequest || strings.TrimSpace(w.Body.String()) != wantRefusedRegistration {
			t.Fatalf("register finish: %d %s", w.Code, w.Body)
		}
		if len(f.startedSessions()) != 0 {
			t.Fatal("an old finish handler started a session")
		}
	})

	t.Run("no second factor budget is used", func(t *testing.T) {
		f := newSF(t)
		budget := account.SecondFactorKey(f.id.ID)

		body, challenge, pending := f.begin(f.passwordStep())
		w := f.finish(challenge, json.RawMessage(`{}`), pending)
		wantRefused(t, "wrong assertion", w)
		if allowed, _ := f.limiter.Peek(budget); !allowed {
			t.Fatal("a wrong assertion took the second factor budget")
		}

		if allowed, _ := f.limiter.Take(budget); !allowed {
			t.Fatal("could not spend the budget")
		}
		body, challenge, pending = f.begin(cookieOf(w, account.PendingCookieName))
		f.key.Count = 2
		if w := f.finish(challenge, f.key.get(body), pending); w.Code != http.StatusOK {
			t.Fatalf("with a spent budget: %d %s", w.Code, w.Body)
		}
		_ = body
	})
}
