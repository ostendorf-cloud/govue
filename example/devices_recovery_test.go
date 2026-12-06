// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/session/devicehttp"
)

// recoveryCodesOf makes a set of recovery codes for the session of cookie.
func recoveryCodesOf(t *testing.T, a *app, cookie *http.Cookie) []string {
	t.Helper()

	w := a.serve(t, accountCall{
		method: http.MethodPost, path: accountPrefix + "/recovery-codes",
		body: map[string]string{"password": acctPassword}, cookie: cookie, token: tokenOf(t, a, cookie),
	})
	var set account.RecoveryCodesResult
	if err := json.Unmarshal(w.Body.Bytes(), &set); err != nil || w.Code != http.StatusOK || len(set.Codes) < 2 {
		t.Fatalf("recovery codes = %d %s", w.Code, w.Body)
	}

	return set.Codes
}

// recoveryIssue posts a token issue with a recovery code in place of the TOTP
// code.
func recoveryIssue(t *testing.T, a *app, password, code string) *httptest.ResponseRecorder {
	t.Helper()

	return a.serve(t, accountCall{method: http.MethodPost, path: tokenPath, body: map[string]string{
		"login": acctLogin, "password": password, "recovery_code": code, "device_name": "New phone",
	}})
}

// refusalOf is the code and the message of an error answer, without the
// request id.
func refusalOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()

	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("error body = %s: %v", w.Body.String(), err)
	}

	return body.Error.Code + ": " + body.Error.Message
}

// TestDeviceTokenIssueWithARecoveryCode signs a native app in with a recovery
// code through the real chain: every other session ends, the new device works,
// the answer counts the codes left, and the code is used up.
func TestDeviceTokenIssueWithARecoveryCode(t *testing.T) {
	t.Parallel()
	var log strings.Builder
	a, clock := newLoggedAccountApp(t, true, 100, &log)

	secret, cookie := newAccount(t, a, clock, acctLogin, acctPassword)
	old := issueToken(t, a, clock, acctLogin, acctPassword, secret, "Lost phone")
	codes := recoveryCodesOf(t, a, cookie)

	// The end of the sessions and the time of the check are two reads of the
	// clock, and the device store refuses a check that is not after the end.
	clock.Add(time.Minute)
	clock.Tick(time.Millisecond)

	w := recoveryIssue(t, a, acctPassword, codes[0])
	if w.Code != http.StatusCreated {
		t.Fatalf("recovery issue = %d %s, want 201", w.Code, w.Body.String())
	}
	if len(w.Result().Cookies()) != 0 {
		t.Fatalf("recovery issue set a cookie: %v", w.Result().Cookies())
	}
	var res devicehttp.TokenResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Token == "" {
		t.Fatalf("recovery issue body = %s, err %v", w.Body.String(), err)
	}
	if want := fmt.Sprintf(`"recovery_codes_left":%d`, len(codes)-1); !strings.Contains(w.Body.String(), want) {
		t.Fatalf("recovery issue body = %s, want %s", w.Body.String(), want)
	}

	if got := notesWith(t, a, res.Token); got != http.StatusOK {
		t.Fatalf("the new token = %d, want 200", got)
	}
	if got := notesWith(t, a, old.Token); got != http.StatusUnauthorized {
		t.Fatalf("the device before the recovery = %d, want 401", got)
	}
	if got := notesStatus(t, a, cookie); got != http.StatusUnauthorized {
		t.Fatalf("the cookie session before the recovery = %d, want 401", got)
	}
	if !strings.Contains(log.String(), "example: owner notice for a used recovery code") {
		t.Fatal("the used recovery code was not logged")
	}
	for _, code := range codes {
		if strings.Contains(log.String(), code) {
			t.Fatal("the log holds a recovery code")
		}
	}

	// The code is used up, and a TOTP issue says nothing about the codes.
	w = recoveryIssue(t, a, acctPassword, codes[0])
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"invalid_credentials"`) {
		t.Fatalf("a spent recovery code = %d %s, want 401 invalid_credentials", w.Code, w.Body.String())
	}
	plain := issueToken(t, a, clock, acctLogin, acctPassword, secret, "Tablet")
	if plain.RecoveryCodesLeft != nil {
		t.Fatalf("a TOTP issue counts the codes: %d", *plain.RecoveryCodesLeft)
	}
}

func TestDeviceTokenIssueWithARecoveryCodeRefusals(t *testing.T) {
	t.Parallel()
	a, clock := newAccountApp(t, true, 100)
	secret, cookie := newAccount(t, a, clock, acctLogin, acctPassword)
	codes := recoveryCodesOf(t, a, cookie)
	clock.Add(time.Minute)

	// A wrong password and a wrong code get the one refusal.
	wrongPassword := recoveryIssue(t, a, "fake-wrong-password", codes[0])
	wrongCode := recoveryIssue(t, a, acctPassword, "AAAA-BBBB-CCCC-DDDD")
	if wrongPassword.Code != http.StatusUnauthorized || wrongCode.Code != http.StatusUnauthorized ||
		refusalOf(t, wrongPassword) != refusalOf(t, wrongCode) {
		t.Fatalf("wrong password = %d %s, wrong code = %d %s, want the same 401",
			wrongPassword.Code, wrongPassword.Body, wrongCode.Code, wrongCode.Body)
	}

	// A TOTP code and a recovery code together are no sign in.
	w := a.serve(t, accountCall{method: http.MethodPost, path: tokenPath, body: map[string]string{
		"login": acctLogin, "password": acctPassword, "code": totpNow(t, secret, clock), "recovery_code": codes[0],
	}})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("both codes = %d %s, want 400", w.Code, w.Body.String())
	}

	// A spent second factor budget answers 429 before the code is checked.
	key := account.SecondFactorKey(subjectOf(t, a, cookie))
	for {
		if allowed, _ := a.accountLimiter.Take(key); !allowed {
			break
		}
	}
	w = recoveryIssue(t, a, acctPassword, codes[0])
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("over budget = %d, Retry-After %q, want 429 with one", w.Code, w.Header().Get("Retry-After"))
	}
	if got := notesStatus(t, a, cookie); got != http.StatusOK {
		t.Fatalf("the session after a refused recovery = %d, want 200", got)
	}
}
