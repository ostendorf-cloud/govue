// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/passkey/passkeytest"
)

// twoStepAccount signs an account up and confirms it. It returns the session
// of the confirmation and the TOTP secret.
func twoStepAccount(t *testing.T, a *app, clock *testClock) (*http.Cookie, string) {
	t.Helper()

	w := a.serve(t, accountCall{
		method: http.MethodPost, path: accountPrefix + "/signup",
		body: map[string]string{"login": acctLogin, "password": acctPassword},
	})
	var signup account.SignupResult
	if err := json.Unmarshal(w.Body.Bytes(), &signup); err != nil || w.Code != http.StatusCreated {
		t.Fatalf("signup = %d %s", w.Code, w.Body)
	}
	clock.Add(time.Minute)
	w = a.serve(t, accountCall{
		method: http.MethodPost, path: accountPrefix + "/confirm",
		body: creds(acctLogin, acctPassword, totpNow(t, signup.Enrolment.Secret, clock)),
	})
	c := sessionCookie(a, w)
	if w.Code != http.StatusOK || c == nil {
		t.Fatalf("confirm = %d %s", w.Code, w.Body)
	}

	return c, signup.Enrolment.Secret
}

// pendingCookie is the last pending login cookie an answer set, or nil.
func pendingCookie(w *httptest.ResponseRecorder) *http.Cookie {
	var last *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == account.PendingCookieName || c.Name == account.PlainPendingCookieName {
			last = c
		}
	}
	if last == nil || last.Value == "" {
		return nil
	}

	return last
}

// passwordStep runs the password step and returns the pending cookie.
func passwordStep(t *testing.T, a *app) (*http.Cookie, account.PasswordStepResult) {
	t.Helper()

	w := a.serve(t, accountCall{
		method: http.MethodPost, path: accountPrefix + "/login/password",
		body: map[string]string{"login": acctLogin, "password": acctPassword},
	})
	var res account.PasswordStepResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || w.Code != http.StatusOK {
		t.Fatalf("password step = %d %s", w.Code, w.Body)
	}
	pending := pendingCookie(w)
	if pending == nil || !res.SecondStep || sessionCookie(a, w) != nil {
		t.Fatalf("password step did not hold a pending login: %s", w.Body)
	}

	return pending, res
}

func secondStep(t *testing.T, a *app, path string, code string, pending *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()

	return a.serve(t, accountCall{
		method: http.MethodPost, path: accountPrefix + path,
		body: map[string]string{"code": code}, cookie: pending,
	})
}

func TestTwoStepLoginPasswordThenTOTP(t *testing.T) {
	t.Parallel()
	a, clock := newAccountApp(t, true, 100)
	_, secret := twoStepAccount(t, a, clock)

	clock.Add(time.Minute)
	pending, res := passwordStep(t, a)
	if !res.TOTP || res.Passkey {
		t.Fatalf("step result = %+v, want totp only", res)
	}

	w := secondStep(t, a, "/login/totp", totpNow(t, secret, clock), pending)
	session := sessionCookie(a, w)
	if w.Code != http.StatusOK || session == nil || notesStatus(t, a, session) != http.StatusOK {
		t.Fatalf("totp step = %d %s", w.Code, w.Body)
	}

	// The pending login is used up: its cookie finds nothing.
	clock.Add(time.Minute)
	w = secondStep(t, a, "/login/totp", totpNow(t, secret, clock), pending)
	if w.Code != http.StatusUnauthorized || sessionCookie(a, w) != nil {
		t.Fatalf("replayed pending cookie = %d %s, want 401", w.Code, w.Body)
	}
}

func TestTwoStepLoginPasswordThenRecoveryCode(t *testing.T) {
	t.Parallel()
	var log strings.Builder
	a, clock := newLoggedAccountApp(t, true, 100, &log)
	first, _ := twoStepAccount(t, a, clock)

	w := a.serve(t, accountCall{
		method: http.MethodPost, path: accountPrefix + "/recovery-codes",
		body: map[string]string{"password": acctPassword}, cookie: first, token: tokenOf(t, a, first),
	})
	var set account.RecoveryCodesResult
	if err := json.Unmarshal(w.Body.Bytes(), &set); err != nil || w.Code != http.StatusOK || len(set.Codes) == 0 {
		t.Fatalf("recovery codes = %d %s", w.Code, w.Body)
	}

	clock.Add(time.Minute)
	pending, _ := passwordStep(t, a)
	w = secondStep(t, a, "/login/recovery", set.Codes[0], pending)
	session := sessionCookie(a, w)
	if w.Code != http.StatusOK || session == nil || notesStatus(t, a, session) != http.StatusOK {
		t.Fatalf("recovery step = %d %s", w.Code, w.Body)
	}
	if !strings.Contains(log.String(), "example: owner notice for a used recovery code") {
		t.Fatal("the used recovery code was not logged")
	}
	if strings.Contains(log.String(), set.Codes[0]) {
		t.Fatal("the log holds a recovery code")
	}

	// The code is used up, and so is the pending login.
	clock.Add(time.Minute)
	pending, _ = passwordStep(t, a)
	w = secondStep(t, a, "/login/recovery", set.Codes[0], pending)
	if w.Code != http.StatusUnauthorized || sessionCookie(a, w) != nil {
		t.Fatalf("used recovery code = %d %s, want 401", w.Code, w.Body)
	}
}

func TestTwoStepLoginPasswordThenPasskey(t *testing.T) {
	t.Parallel()
	a, clock := newPasskeyApp(t, 100)
	first, _ := twoStepAccount(t, a, clock)
	token := tokenOf(t, a, first)

	auth, err := passkeytest.NewAuthenticator(passkeyOrigin, passkeyRPID)
	if err != nil {
		t.Fatal(err)
	}
	w := a.passkeyCall(t, passkeyPrefix+"/register/begin", map[string]any{}, token, first)
	if w.Code != http.StatusOK {
		t.Fatalf("register begin = %d %s", w.Code, w.Body)
	}
	challenge := passkeyChallenge(t, w)
	credential, err := auth.Create(w.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	w = a.passkeyCall(t, passkeyPrefix+"/register/finish",
		map[string]any{"credential": credential, "name": "Laptop"}, token, first, challenge)
	if w.Code != http.StatusCreated {
		t.Fatalf("register finish = %d %s", w.Code, w.Body)
	}

	clock.Add(time.Minute)
	pending, res := passwordStep(t, a)
	if !res.Passkey || !res.TOTP {
		t.Fatalf("step result = %+v, want passkey and totp", res)
	}

	w = a.passkeyCall(t, passkeyPrefix+"/second-factor/begin", map[string]any{}, "", pending)
	if w.Code != http.StatusOK {
		t.Fatalf("second factor begin = %d %s", w.Code, w.Body)
	}
	challenge = passkeyChallenge(t, w)
	held := pendingCookie(w)
	if held == nil || held.Value == pending.Value {
		t.Fatal("begin did not put the pending login back under a fresh token")
	}
	assertion, err := auth.Get(w.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	// The begin spent the old token: a replay of the first cookie finds
	// nothing.
	if w := a.passkeyCall(t, passkeyPrefix+"/second-factor/begin", map[string]any{}, "", pending); w.Code != http.StatusUnauthorized {
		t.Fatalf("begin with the old pending cookie = %d %s, want 401", w.Code, w.Body)
	}

	w = a.passkeyCall(t, passkeyPrefix+"/second-factor/finish", map[string]any{"credential": assertion}, "", held, challenge)
	session := sessionCookie(a, w)
	if w.Code != http.StatusOK || session == nil || notesStatus(t, a, session) != http.StatusOK {
		t.Fatalf("second factor finish = %d %s", w.Code, w.Body)
	}

	// The pending login is gone: its last cookie finds nothing.
	w = a.passkeyCall(t, passkeyPrefix+"/second-factor/begin", map[string]any{}, "", held)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("begin after the finish = %d %s, want 401", w.Code, w.Body)
	}
}

func TestTwoStepLoginAndTheOneShotLoginCoexist(t *testing.T) {
	t.Parallel()
	a, clock := newAccountApp(t, true, 100)
	_, secret := twoStepAccount(t, a, clock)

	clock.Add(time.Minute)
	w := a.serve(t, accountCall{
		method: http.MethodPost, path: accountPrefix + "/login",
		body: creds(acctLogin, acctPassword, totpNow(t, secret, clock)),
	})
	if session := sessionCookie(a, w); w.Code != http.StatusOK || session == nil {
		t.Fatalf("one shot login = %d %s", w.Code, w.Body)
	}
}

func TestTwoStepPasskeyRoutesAreOffWithoutRPID(t *testing.T) {
	t.Parallel()
	a, clock := newAccountApp(t, true, 100)
	_, _ = twoStepAccount(t, a, clock)

	pending, res := passwordStep(t, a)
	if res.Passkey {
		t.Fatal("the password step offers a passkey with passkeys off")
	}
	for _, route := range []string{"/second-factor/begin", "/second-factor/finish"} {
		if w := a.passkeyCall(t, passkeyPrefix+route, map[string]any{}, "", pending); w.Code != http.StatusNotFound {
			t.Fatalf("%s without PASSKEY_RP_ID = %d, want 404", route, w.Code)
		}
	}
}
