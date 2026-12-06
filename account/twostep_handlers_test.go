// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/accounttest"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// tsOptions shapes a two step handler fixture.
type tsOptions struct {
	burst        int // above zero sets an account limiter of burst per minute
	noRecovery   bool
	passwordOnly bool
	plainHTTP    bool
	noRegister   bool

	// afterEnd runs after the EndSessions callback when set.
	afterEnd func(id string)
	// onRecoveryUsed is ServiceConfig.OnRecoveryCodeUsed when set.
	onRecoveryUsed func(id account.Identity, left int)
}

// tsFixture is a handler fixture with a pending store and a recovery store the
// test can fail, and, unless told otherwise, a confirmed account.
type tsFixture struct {
	*hFixture

	pending  *failingPending
	recovery *failingRecovery
	limiter  *ratelimit.Limiter
	secret   string
	id       account.Identity
	cookie   string
}

func newTSFixture(t *testing.T, o tsOptions) *tsFixture {
	t.Helper()

	ts := &tsFixture{cookie: account.PendingCookieName}
	if o.plainHTTP {
		ts.cookie = account.PlainPendingCookieName
	}

	var f *hFixture
	if o.burst > 0 {
		ts.limiter = ratelimit.New(o.burst, time.Minute, 100)
		ts.limiter.Now = func() time.Time { return f.now() }
	}

	f = newHFixtureWith(t, func(hf *hFixture, cfg *account.ServiceConfig) {
		memory, err := account.NewMemoryPendingStore(account.MemoryPendingConfig{Now: hf.now})
		if err != nil {
			t.Fatalf("NewMemoryPendingStore: %v", err)
		}
		ts.pending = &failingPending{MemoryPendingStore: memory}
		cfg.Pending = ts.pending
		if !o.noRecovery {
			ts.recovery = &failingRecovery{MemoryRecoveryStore: accounttest.NewMemoryRecoveryStore()}
			cfg.Recovery = ts.recovery
		}
		cfg.AllowPasswordOnly = o.passwordOnly
		if o.afterEnd != nil {
			end := cfg.EndSessions
			cfg.EndSessions = func(ctx context.Context, id string) error {
				err := end(ctx, id)
				o.afterEnd(id)

				return err
			}
		}
		if o.onRecoveryUsed != nil {
			cfg.OnRecoveryCodeUsed = func(_ context.Context, id account.Identity, left int) {
				o.onRecoveryUsed(id, left)
			}
		}
	}, func(cfg *account.HandlerConfig) {
		if ts.limiter != nil {
			cfg.AccountLimiter = ts.limiter
		}
		cfg.AllowPlainHTTP = o.plainHTTP
	})
	ts.hFixture = f

	if !o.noRegister {
		ts.secret = f.register()
		rec, err := f.store.FindByLogin(t.Context(), hLogin)
		if err != nil {
			t.Fatalf("find: %v", err)
		}
		ts.id = account.Identity{ID: rec.ID, Login: rec.Login}
	}

	return ts
}

// pendingCookie returns the pending login cookie the answer sets, or nil.
func (ts *tsFixture) pendingCookie(w *httptest.ResponseRecorder) *http.Cookie {
	ts.t.Helper()

	var found *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == ts.cookie {
			if found != nil {
				ts.t.Fatalf("the answer sets the pending cookie twice")
			}
			found = c
		}
	}

	return found
}

// wantCleared fails the test unless the answer clears the pending cookie.
func (ts *tsFixture) wantCleared(w *httptest.ResponseRecorder) {
	ts.t.Helper()

	c := ts.pendingCookie(w)
	if c == nil || c.Value != "" || c.MaxAge >= 0 {
		ts.t.Fatalf("pending cookie = %+v, want it cleared", c)
	}
}

// wantFresh fails the test unless the answer sets a pending cookie other than
// old, and returns its value.
func (ts *tsFixture) wantFresh(w *httptest.ResponseRecorder, old string) string {
	ts.t.Helper()

	c := ts.pendingCookie(w)
	if c == nil || c.Value == "" || c.Value == old || c.MaxAge <= 0 {
		ts.t.Fatalf("pending cookie = %+v, want a fresh token", c)
	}

	return c.Value
}

// passwordStep runs the password step for hLogin and returns the pending
// login token from its cookie.
func (ts *tsFixture) passwordStep() string {
	ts.t.Helper()

	w := ts.post(ts.handlers.LoginPassword(), asJSON(ts.t, map[string]string{"login": hLogin, "password": hPassword}))
	if w.Code != http.StatusOK {
		ts.t.Fatalf("password step = %d %s, want 200", w.Code, w.Body.String())
	}

	return ts.wantFresh(w, "")
}

// second posts one second step with the pending login token in its cookie.
func (ts *tsFixture) second(h http.Handler, token, code string) *httptest.ResponseRecorder {
	ts.t.Helper()

	return ts.post(h, asJSON(ts.t, map[string]string{"code": code}), withCookie(ts.cookie, token))
}

// recoveryCodes makes a set of recovery codes for the account through the
// handler and leaves no session and no derivation count behind.
func (ts *tsFixture) recoveryCodes() []string {
	ts.t.Helper()

	ts.setCurrent(ts.id, true)
	w := ts.post(ts.handlers.ReplaceRecoveryCodes(), asJSON(ts.t, map[string]string{"password": hPassword}))
	if w.Code != http.StatusOK {
		ts.t.Fatalf("replace = %d %s, want 200", w.Code, w.Body.String())
	}
	var res account.RecoveryCodesResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		ts.t.Fatalf("replace body: %v", err)
	}
	ts.setCurrent(account.Identity{}, false)
	ts.derivations.Store(0)

	return res.Codes
}

// wrongCode returns a six digit code that differs from code in every digit.
func wrongCode(code string) string {
	var b strings.Builder
	for _, r := range code {
		b.WriteRune('0' + (r-'0'+5)%10)
	}

	return b.String()
}

func withCookie(name, value string) func(*http.Request) {
	return func(r *http.Request) { r.AddCookie(&http.Cookie{Name: name, Value: value}) }
}

// wantNoCause fails the test unless the answer is an opaque 500 that carries
// none of the texts.
func wantNoCause(t *testing.T, w *httptest.ResponseRecorder, texts ...string) {
	t.Helper()

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d %s, want 500", w.Code, w.Body.String())
	}
	if got := readError(t, w).Error.Code; got != api.CodeInternal {
		t.Fatalf("code = %q, want %q", got, api.CodeInternal)
	}
	for _, text := range texts {
		if strings.Contains(w.Body.String(), text) {
			t.Fatalf("the answer carries the cause %q", text)
		}
	}
}

func TestSecondFactorKey(t *testing.T) {
	t.Parallel()

	const id, other = "fake-account-id-7", "fake-account-id-8"

	key := account.SecondFactorKey(id)
	if raw, err := hex.DecodeString(key); err != nil || len(raw) != 32 || key != strings.ToLower(key) {
		t.Fatalf("key = %q, want 64 lower case hex digits", key)
	}
	if strings.Contains(key, id) {
		t.Fatal("the key carries the raw account id")
	}
	if account.SecondFactorKey(id) != key {
		t.Fatal("the key is not deterministic")
	}
	if account.SecondFactorKey(other) == key {
		t.Fatal("two accounts share a key")
	}
	if account.WrongPasswordKey(id) == key {
		t.Fatal("the key collides with the wrong password key")
	}
}

func TestHandlerLoginPassword(t *testing.T) {
	t.Parallel()

	t.Run("a right password sets the pending cookie and starts no session", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})

		w := ts.post(ts.handlers.LoginPassword(), asJSON(t, map[string]string{"login": hLogin, "password": hPassword}))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d %s, want 200", w.Code, w.Body.String())
		}
		var res account.PasswordStepResult
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatalf("body: %v", err)
		}
		if res != (account.PasswordStepResult{SecondStep: true, TOTP: true}) {
			t.Fatalf("result = %+v, want a second step by TOTP", res)
		}
		if ts.startedCount() != 0 {
			t.Fatal("the password step started a session")
		}

		c := ts.pendingCookie(w)
		if c == nil || c.Value == "" {
			t.Fatalf("pending cookie = %+v, want one", c)
		}
		if c.Path != "/" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Domain != "" {
			t.Fatalf("pending cookie = %+v, want host only, Secure, HttpOnly, SameSite Strict on /", c)
		}
		if want := int(account.PendingLifetime / time.Second); c.MaxAge != want {
			t.Fatalf("MaxAge = %d, want %d", c.MaxAge, want)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("Cache-Control = %q, want no-store", w.Header().Get("Cache-Control"))
		}
	})

	t.Run("a plain HTTP site gets the cookie without the prefix and Secure", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{plainHTTP: true})

		token := ts.passwordStep()
		w := ts.post(ts.handlers.LoginPassword(), asJSON(t, map[string]string{"login": hLogin, "password": hPassword}))
		if c := ts.pendingCookie(w); c == nil || c.Secure {
			t.Fatalf("pending cookie = %+v, want one without Secure", c)
		}

		// The prefixed name is not read on such a site.
		refused := ts.post(ts.handlers.LoginTOTP(), asJSON(t, map[string]string{"code": ts.code(ts.secret)}),
			withCookie(account.PendingCookieName, token))
		if refused.Code != http.StatusUnauthorized {
			t.Fatalf("prefixed cookie = %d, want 401", refused.Code)
		}
		if ok := ts.second(ts.handlers.LoginTOTP(), token, ts.code(ts.secret)); ok.Code != http.StatusOK {
			t.Fatalf("plain cookie = %d %s, want 200", ok.Code, ok.Body.String())
		}
	})

	t.Run("the password alone signs in when the site allows it", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{noRegister: true, passwordOnly: true})
		ts.signUp(hLogin, hPassword)

		w := ts.post(ts.handlers.LoginPassword(), asJSON(t, map[string]string{"login": hLogin, "password": hPassword}))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d %s, want 200", w.Code, w.Body.String())
		}
		var res account.PasswordStepResult
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatalf("body: %v", err)
		}
		if res != (account.PasswordStepResult{Login: hLogin}) {
			t.Fatalf("result = %+v, want the login and no second step", res)
		}
		if ts.startedCount() != 1 {
			t.Fatalf("sessions started = %d, want 1", ts.startedCount())
		}
		ts.wantCleared(w)
	})

	t.Run("no second factor answers 403 and starts nothing", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{noRegister: true})
		ts.signUp(hLogin, hPassword)

		w := ts.post(ts.handlers.LoginPassword(), asJSON(t, map[string]string{"login": hLogin, "password": hPassword}))
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d %s, want 403", w.Code, w.Body.String())
		}
		if got := readError(t, w).Error.Code; got != account.CodeNoSecondFactor {
			t.Fatalf("code = %q, want %q", got, account.CodeNoSecondFactor)
		}
		if ts.startedCount() != 0 || ts.pendingCookie(w) != nil {
			t.Fatal("a refused password step started a session or set the cookie")
		}
	})

	t.Run("a failing StartSession answers 500", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{noRegister: true, passwordOnly: true})
		ts.signUp(hLogin, hPassword)
		ts.startErr = errors.New("start failed")

		w := ts.post(ts.handlers.LoginPassword(), asJSON(t, map[string]string{"login": hLogin, "password": hPassword}))
		wantNoCause(t, w, "start failed")
	})
}

func TestHandlerLoginTOTP(t *testing.T) {
	t.Parallel()

	t.Run("a right code clears the cookie and starts one session", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		token := ts.passwordStep()

		w := ts.second(ts.handlers.LoginTOTP(), token, ts.code(ts.secret))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d %s, want 200", w.Code, w.Body.String())
		}
		var res account.LoginResult
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatalf("body: %v", err)
		}
		if res.Login != hLogin {
			t.Fatalf("login = %q, want %q", res.Login, hLogin)
		}
		if ts.startedCount() != 1 {
			t.Fatalf("sessions started = %d, want 1", ts.startedCount())
		}
		ts.wantCleared(w)

		// The token is single use.
		if again := ts.second(ts.handlers.LoginTOTP(), token, ts.code(ts.secret)); again.Code != http.StatusUnauthorized {
			t.Fatalf("second use = %d, want 401", again.Code)
		}
	})

	t.Run("a wrong code sets a fresh cookie that still finishes the login", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		token := ts.passwordStep()

		w := ts.second(ts.handlers.LoginTOTP(), token, wrongCode(ts.code(ts.secret)))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d %s, want 401", w.Code, w.Body.String())
		}
		fresh := ts.wantFresh(w, token)
		if ts.startedCount() != 0 {
			t.Fatal("a wrong code started a session")
		}

		if old := ts.second(ts.handlers.LoginTOTP(), token, ts.code(ts.secret)); old.Code != http.StatusUnauthorized {
			t.Fatalf("old token = %d, want 401", old.Code)
		}
		ok := ts.second(ts.handlers.LoginTOTP(), fresh, ts.code(ts.secret))
		if ok.Code != http.StatusOK {
			t.Fatalf("fresh token = %d %s, want 200", ok.Code, ok.Body.String())
		}
	})

	t.Run("the last wrong code ends the login and clears the cookie", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		token := ts.passwordStep()

		var w *httptest.ResponseRecorder
		for range account.PendingAttempts {
			w = ts.second(ts.handlers.LoginTOTP(), token, wrongCode(ts.code(ts.secret)))
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", w.Code)
			}
			if c := ts.pendingCookie(w); c != nil && c.Value != "" {
				token = c.Value
			}
		}
		ts.wantCleared(w)
	})

	t.Run("an expired login clears the cookie", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		token := ts.passwordStep()
		ts.advance(account.PendingLifetime + time.Second)

		w := ts.second(ts.handlers.LoginTOTP(), token, ts.code(ts.secret))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
		ts.wantCleared(w)
	})

	t.Run("no cookie answers 401 and starts nothing", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		ts.passwordStep()

		w := ts.post(ts.handlers.LoginTOTP(), asJSON(t, map[string]string{"code": ts.code(ts.secret)}))
		if w.Code != http.StatusUnauthorized || ts.startedCount() != 0 {
			t.Fatalf("status = %d, sessions %d, want 401 and none", w.Code, ts.startedCount())
		}
	})

	t.Run("a failing pending store answers 500 and clears the cookie", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		token := ts.passwordStep()
		takeErr := errors.New("take failed")
		ts.pending.takeErr.Store(&takeErr)

		w := ts.second(ts.handlers.LoginTOTP(), token, ts.code(ts.secret))
		wantNoCause(t, w, "take failed")
		ts.wantCleared(w)
		if ts.startedCount() != 0 {
			t.Fatal("a failed second step started a session")
		}
	})

	t.Run("a failing StartSession answers 500", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		token := ts.passwordStep()
		ts.startErr = errors.New("start failed")

		wantNoCause(t, ts.second(ts.handlers.LoginTOTP(), token, ts.code(ts.secret)), "start failed")
	})
}

func TestHandlerSecondStep_accountLimiter(t *testing.T) {
	t.Parallel()

	t.Run("a right code takes no token", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{burst: 1})
		token := ts.passwordStep()

		if w := ts.second(ts.handlers.LoginTOTP(), token, ts.code(ts.secret)); w.Code != http.StatusOK {
			t.Fatalf("status = %d %s, want 200", w.Code, w.Body.String())
		}
		if allowed, _ := ts.limiter.Peek(account.SecondFactorKey(ts.id.ID)); !allowed {
			t.Fatal("a right code took a token of the budget")
		}
	})

	t.Run("a wrong code takes one token, then the budget answers 429", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{burst: 1})
		token := ts.passwordStep()

		w := ts.second(ts.handlers.LoginTOTP(), token, wrongCode(ts.code(ts.secret)))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("wrong code = %d, want 401", w.Code)
		}
		token = ts.wantFresh(w, token)

		w = ts.second(ts.handlers.LoginTOTP(), token, ts.code(ts.secret))
		if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
			t.Fatalf("over budget = %d, Retry-After %q, want 429 with Retry-After", w.Code, w.Header().Get("Retry-After"))
		}
		ts.wantFresh(w, token)
		if ts.startedCount() != 0 {
			t.Fatal("a refused peek started a session")
		}
	})

	t.Run("a refused peek costs the pending login no attempt", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{burst: 1})
		token := ts.passwordStep()
		if allowed, _ := ts.limiter.Take(account.SecondFactorKey(ts.id.ID)); !allowed {
			t.Fatal("the first take was refused")
		}

		for range account.PendingAttempts + 1 {
			w := ts.second(ts.handlers.LoginTOTP(), token, ts.code(ts.secret))
			if w.Code != http.StatusTooManyRequests {
				t.Fatalf("status = %d %s, want 429", w.Code, w.Body.String())
			}
			token = ts.wantFresh(w, token)
		}

		ts.advance(time.Minute)
		if w := ts.second(ts.handlers.LoginTOTP(), token, ts.code(ts.secret)); w.Code != http.StatusOK {
			t.Fatalf("after the refill = %d %s, want 200", w.Code, w.Body.String())
		}
	})

	t.Run("TOTP and recovery codes share one budget", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{burst: 1})
		codes := ts.recoveryCodes()
		token := ts.passwordStep()

		w := ts.second(ts.handlers.LoginTOTP(), token, wrongCode(ts.code(ts.secret)))
		token = ts.wantFresh(w, token)

		w = ts.second(ts.handlers.LoginRecovery(), token, codes[0])
		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("recovery after a wrong TOTP code = %d, want 429", w.Code)
		}
		if left, err := ts.recovery.RecoveryCodesLeft(t.Context(), ts.id.ID); err != nil || left != account.RecoveryCodeCount {
			t.Fatalf("codes left = %d, %v, want %d", left, err, account.RecoveryCodeCount)
		}
	})

	t.Run("a failed hold ends the login with the one refusal", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{burst: 1})
		token := ts.passwordStep()
		putErr := errors.New("put failed")
		ts.pending.putErr.Store(&putErr)

		w := ts.second(ts.handlers.LoginTOTP(), token, ts.code(ts.secret))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d %s, want 401", w.Code, w.Body.String())
		}
		ts.wantCleared(w)
		if !strings.Contains(ts.logs.String(), "store write failed") {
			t.Fatal("the failed write was not logged")
		}
	})

	t.Run("a failed take on the hold answers 500", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{burst: 1})
		token := ts.passwordStep()
		takeErr := errors.New("take failed")
		ts.pending.takeErr.Store(&takeErr)

		w := ts.second(ts.handlers.LoginTOTP(), token, ts.code(ts.secret))
		wantNoCause(t, w, "take failed")
		ts.wantCleared(w)
	})
}

func TestHandlerLoginRecovery(t *testing.T) {
	t.Parallel()

	t.Run("a right code ends every other session and starts one", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		codes := ts.recoveryCodes()
		token := ts.passwordStep()

		w := ts.second(ts.handlers.LoginRecovery(), token, codes[0])
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d %s, want 200", w.Code, w.Body.String())
		}
		var res account.RecoveryLoginResult
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatalf("body: %v", err)
		}
		if res != (account.RecoveryLoginResult{Login: hLogin, RecoveryCodesLeft: account.RecoveryCodeCount - 1}) {
			t.Fatalf("result = %+v", res)
		}
		if ts.endedCount() != 1 || ts.startedCount() != 1 {
			t.Fatalf("ended %d, started %d, want 1 and 1", ts.endedCount(), ts.startedCount())
		}
		ts.wantCleared(w)
	})

	t.Run("a failed count signs in with -1", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		codes := ts.recoveryCodes()
		token := ts.passwordStep()
		ts.recovery.leftErr = errors.New("count failed")

		w := ts.second(ts.handlers.LoginRecovery(), token, codes[0])
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d %s, want 200", w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), `"recovery_codes_left":-1`) {
			t.Fatalf("body = %s, want recovery_codes_left -1", w.Body.String())
		}
	})

	t.Run("a failed EndSessions answers 500 and starts no session", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		codes := ts.recoveryCodes()
		token := ts.passwordStep()
		ts.endAllErr = errors.New("end failed")

		w := ts.second(ts.handlers.LoginRecovery(), token, codes[0])
		wantNoCause(t, w, "end failed")
		ts.wantCleared(w)
		if ts.startedCount() != 0 {
			t.Fatal("a session started though the other sessions did not end")
		}
	})

	t.Run("a wrong code sets a fresh cookie", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		codes := ts.recoveryCodes()
		token := ts.passwordStep()

		w := ts.second(ts.handlers.LoginRecovery(), token, "AAAA-BBBB-CCCC-DDDD")
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
		fresh := ts.wantFresh(w, token)
		if ok := ts.second(ts.handlers.LoginRecovery(), fresh, codes[1]); ok.Code != http.StatusOK {
			t.Fatalf("fresh token = %d %s, want 200", ok.Code, ok.Body.String())
		}
	})

	t.Run("without a recovery store both routes answer 404 before the body", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{noRecovery: true})
		token := ts.passwordStep()
		ts.setCurrent(ts.id, true)

		for _, h := range []http.Handler{ts.handlers.LoginRecovery(), ts.handlers.ReplaceRecoveryCodes()} {
			w := ts.callReader(h, http.MethodPost, unreadable{t}, withCookie(ts.cookie, token))
			if w.Code != http.StatusNotFound {
				t.Fatalf("status = %d %s, want 404", w.Code, w.Body.String())
			}
			if ts.pendingCookie(w) != nil {
				t.Fatal("the 404 touched the pending cookie")
			}
		}
		if w := ts.second(ts.handlers.LoginTOTP(), token, ts.code(ts.secret)); w.Code != http.StatusOK {
			t.Fatalf("the pending login after the 404 = %d, want 200", w.Code)
		}
	})
}

func TestHandlerReplaceRecoveryCodes(t *testing.T) {
	t.Parallel()

	replace := func(ts *tsFixture, password string) *httptest.ResponseRecorder {
		return ts.post(ts.handlers.ReplaceRecoveryCodes(), asJSON(ts.t, map[string]string{"password": password}))
	}

	t.Run("a right password answers a fresh set", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		old := ts.recoveryCodes()
		ts.setCurrent(ts.id, true)

		w := replace(ts, hPassword)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d %s, want 200", w.Code, w.Body.String())
		}
		var res account.RecoveryCodesResult
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
			t.Fatalf("body: %v", err)
		}
		if len(res.Codes) != account.RecoveryCodeCount || res.Codes[0] == old[0] {
			t.Fatalf("codes = %v, want %d fresh ones", res.Codes, account.RecoveryCodeCount)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("the codes may be cached")
		}

		token := ts.passwordStep()
		if w := ts.second(ts.handlers.LoginRecovery(), token, old[0]); w.Code != http.StatusUnauthorized {
			t.Fatalf("a code of the old set = %d, want 401", w.Code)
		}
	})

	t.Run("a wrong password answers 403", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		ts.setCurrent(ts.id, true)

		w := replace(ts, hWrong)
		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d %s, want 403", w.Code, w.Body.String())
		}
		if got := readError(t, w).Error.Code; got != account.CodeInvalidCredentials {
			t.Fatalf("code = %q, want %q", got, account.CodeInvalidCredentials)
		}
	})

	t.Run("no session answers 401 before the body", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})

		w := ts.callReader(ts.handlers.ReplaceRecoveryCodes(), http.MethodPost, unreadable{t})
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", w.Code)
		}
	})

	t.Run("a failing session store answers 503", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		ts.mu.Lock()
		ts.currentErr = errors.New("sessions down")
		ts.mu.Unlock()

		w := ts.callReader(ts.handlers.ReplaceRecoveryCodes(), http.MethodPost, unreadable{t})
		if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), "sessions down") {
			t.Fatalf("answer = %d %s, want an opaque 503", w.Code, w.Body.String())
		}
	})

	t.Run("a failing recovery store answers 500", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		ts.setCurrent(ts.id, true)
		ts.recovery.replaceErr = errors.New("replace failed")

		wantNoCause(t, replace(ts, hPassword), "replace failed")
	})

	t.Run("the wrong password budget is peeked first and taken on a wrong one", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{burst: 1})
		ts.setCurrent(ts.id, true)

		if w := replace(ts, hPassword); w.Code != http.StatusOK {
			t.Fatalf("right password = %d, want 200", w.Code)
		}
		if w := replace(ts, hWrong); w.Code != http.StatusForbidden {
			t.Fatalf("wrong password = %d, want 403", w.Code)
		}

		ts.derivations.Store(0)
		w := replace(ts, hPassword)
		if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
			t.Fatalf("over budget = %d, want 429 with Retry-After", w.Code)
		}
		if ts.derivations.Load() != 0 {
			t.Fatal("a request over the budget derived a hash")
		}
		if allowed, _ := ts.limiter.Peek(account.SecondFactorKey(ts.id.ID)); !allowed {
			t.Fatal("a wrong password took the second factor budget")
		}
	})
}

// Every refused second step answers with one body, the body of a failed
// login, so a client cannot tell which check refused it.
func TestHandlerSecondStep_everyRefusalIsTheSame(t *testing.T) {
	t.Parallel()

	refusals := []struct {
		name  string
		burst int
		do    func(ts *tsFixture) *httptest.ResponseRecorder
	}{
		{"wrong password", 0, func(ts *tsFixture) *httptest.ResponseRecorder {
			return ts.post(ts.handlers.LoginPassword(), asJSON(ts.t, map[string]string{"login": hLogin, "password": hWrong}))
		}},
		{"unknown login", 0, func(ts *tsFixture) *httptest.ResponseRecorder {
			return ts.post(ts.handlers.LoginPassword(), asJSON(ts.t, map[string]string{"login": "nobody@example.com", "password": hPassword}))
		}},
		{"no cookie", 0, func(ts *tsFixture) *httptest.ResponseRecorder {
			return ts.post(ts.handlers.LoginTOTP(), asJSON(ts.t, map[string]string{"code": ts.code(ts.secret)}))
		}},
		{"unknown token", 0, func(ts *tsFixture) *httptest.ResponseRecorder {
			return ts.second(ts.handlers.LoginTOTP(), "unknown", ts.code(ts.secret))
		}},
		{"unknown token with a limiter", 3, func(ts *tsFixture) *httptest.ResponseRecorder {
			return ts.second(ts.handlers.LoginTOTP(), "unknown", ts.code(ts.secret))
		}},
		{"wrong TOTP code", 0, func(ts *tsFixture) *httptest.ResponseRecorder {
			return ts.second(ts.handlers.LoginTOTP(), ts.passwordStep(), wrongCode(ts.code(ts.secret)))
		}},
		{"wrong TOTP code with a limiter", 3, func(ts *tsFixture) *httptest.ResponseRecorder {
			return ts.second(ts.handlers.LoginTOTP(), ts.passwordStep(), wrongCode(ts.code(ts.secret)))
		}},
		{"empty code", 0, func(ts *tsFixture) *httptest.ResponseRecorder {
			return ts.second(ts.handlers.LoginTOTP(), ts.passwordStep(), "")
		}},
		{"expired login", 0, func(ts *tsFixture) *httptest.ResponseRecorder {
			token := ts.passwordStep()
			ts.advance(account.PendingLifetime + time.Second)

			return ts.second(ts.handlers.LoginTOTP(), token, ts.code(ts.secret))
		}},
		{"wrong recovery code", 0, func(ts *tsFixture) *httptest.ResponseRecorder {
			return ts.second(ts.handlers.LoginRecovery(), ts.passwordStep(), "AAAA-BBBB-CCCC-DDDD")
		}},
	}

	var want string
	for _, tt := range refusals {
		ts := newTSFixture(t, tsOptions{burst: tt.burst})
		w := tt.do(ts)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s: status = %d %s, want 401", tt.name, w.Code, w.Body.String())
		}
		if want == "" {
			want = w.Body.String()
		}
		if got := w.Body.String(); got != want {
			t.Fatalf("%s: body = %s, want %s", tt.name, got, want)
		}
		if ts.startedCount() != 0 {
			t.Fatalf("%s: a refusal started a session", tt.name)
		}
	}
}

// A code, a recovery code, a password or a pending token never reaches the
// log of the two step routes, on success or failure.
func TestTwoStepHandlers_noSecretReachesTheLog(t *testing.T) {
	t.Parallel()

	ts := newTSFixture(t, tsOptions{burst: 3})
	codes := ts.recoveryCodes()

	token := ts.passwordStep()
	wrong := wrongCode(ts.code(ts.secret))
	w := ts.second(ts.handlers.LoginTOTP(), token, wrong)
	fresh := ts.wantFresh(w, token)
	putErr := errors.New("put failed")
	ts.pending.putErr.Store(&putErr)
	ts.second(ts.handlers.LoginRecovery(), fresh, codes[0])
	ts.pending.putErr.Store(nil)

	token2 := ts.passwordStep()
	ts.endAllErr = errors.New("end failed")
	ts.second(ts.handlers.LoginRecovery(), token2, codes[1])

	logs := ts.logs.String()
	if logs == "" {
		t.Fatal("the fixture logged nothing, so the check proves nothing")
	}
	for name, value := range map[string]string{
		"password": hPassword, "wrong code": wrong, "token": token, "fresh token": fresh,
		"second token": token2, "recovery code": codes[0], "other recovery code": codes[1],
	} {
		if strings.Contains(logs, value) {
			t.Errorf("the log carries the %s", name)
		}
	}
}
