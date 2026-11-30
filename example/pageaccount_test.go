// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
)

const (
	pageNewLogin = "dave@example.net"
	pageEmail    = accountPrefix + "/email"
	pageConfirm  = accountPrefix + "/email/confirm"
)

// waitPageMail blocks until the mails answered so far have left.
func waitPageMail(t *testing.T, a *app) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	if err := a.accountPage.Wait(ctx); err != nil {
		t.Fatalf("Wait: %v", err)
	}
}

// requestMailChange posts a mail change request as the session of cookie.
func requestMailChange(t *testing.T, a *app, cookie *http.Cookie, password, newEmail string) *httptest.ResponseRecorder {
	t.Helper()

	return a.serve(t, accountCall{
		method: http.MethodPost, path: pageEmail, cookie: cookie, token: tokenOf(t, a, cookie),
		body: map[string]string{"current_password": password, "new_email": newEmail},
	})
}

// linkToken returns the token of the link in a confirmation mail.
func linkToken(t *testing.T, body string) string {
	t.Helper()

	_, rest, ok := strings.Cut(body, "?token=")
	if !ok || len(strings.Fields(rest)) == 0 {
		t.Fatal("the confirmation mail holds no token link")
	}

	return strings.Fields(rest)[0]
}

// The whole mail change over the real chain: the request behind the session and
// the CSRF token, the confirmation with neither, a notice to the old address,
// and the old session gone afterwards.
func TestAccountPageMailChangeOverHTTP(t *testing.T) {
	t.Parallel()
	a, clock := newAccountApp(t, true, 100)

	cookie := enrol(t, a, clock, acctLogin, nil, "")
	if cookie == nil {
		t.Fatal("the account has no session")
	}

	if w := requestMailChange(t, a, cookie, acctPassword, pageNewLogin); w.Code != http.StatusAccepted {
		t.Fatalf("request = %d %s, want 202", w.Code, w.Body.String())
	}
	waitPageMail(t, a)

	if a.pageSender.n != 1 || len(a.pageSender.last.To) != 1 || a.pageSender.last.To[0] != pageNewLogin {
		t.Fatalf("sender = %d %+v, want one confirmation mail to the new address", a.pageSender.n, a.pageSender.last)
	}
	token := linkToken(t, a.pageSender.last.Body)

	// The confirmation carries no cookie and no CSRF token.
	w := a.serve(t, accountCall{method: http.MethodPost, path: pageConfirm, body: map[string]string{"token": token}})
	if w.Code != http.StatusOK || w.Body.Len() != 0 {
		t.Fatalf("confirm = %d %q, want an empty 200", w.Code, w.Body.String())
	}
	if got := w.Result().Cookies(); len(got) != 0 {
		t.Errorf("confirm set %d cookies, want none", len(got))
	}
	waitPageMail(t, a)

	if a.pageSender.n != 2 || a.pageSender.last.To[0] != acctLogin || strings.Contains(a.pageSender.last.Body, token) {
		t.Errorf("sender = %d %+v, want a notice to the old address without the token", a.pageSender.n, a.pageSender.last)
	}
	if got := notesStatus(t, a, cookie); got != http.StatusUnauthorized {
		t.Errorf("old session = %d, want 401 after the change", got)
	}

	// The old login is free and the new one is taken.
	signup := func(login string) int {
		return a.serve(t, accountCall{
			method: http.MethodPost, path: accountPrefix + "/signup",
			body: map[string]string{"login": login, "password": acctPassword},
		}).Code
	}
	if got := signup(pageNewLogin); got != http.StatusConflict {
		t.Errorf("signup with the new login = %d, want 409", got)
	}
	if got := signup(acctLogin); got != http.StatusCreated {
		t.Errorf("signup with the old login = %d, want 201", got)
	}

	// The token works once.
	w = a.serve(t, accountCall{method: http.MethodPost, path: pageConfirm, body: map[string]string{"token": token}})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "token_invalid") {
		t.Errorf("replay = %d %s, want 400 token_invalid", w.Code, w.Body.String())
	}
}

func TestAccountPageMailChangeRefusals(t *testing.T) {
	t.Parallel()
	a, clock := newAccountApp(t, true, 100)

	cookie := enrol(t, a, clock, acctLogin, nil, "")
	if cookie == nil {
		t.Fatal("the account has no session")
	}

	body := map[string]string{"current_password": acctPassword, "new_email": pageNewLogin}

	t.Run("no session", func(t *testing.T) {
		t.Parallel()

		if w := a.serve(t, accountCall{method: http.MethodPost, path: pageEmail, body: body}); w.Code != http.StatusUnauthorized {
			t.Errorf("request without a session = %d, want 401", w.Code)
		}
	})

	t.Run("no CSRF token", func(t *testing.T) {
		t.Parallel()

		if w := a.serve(t, accountCall{method: http.MethodPost, path: pageEmail, cookie: cookie, body: body}); w.Code != http.StatusForbidden {
			t.Errorf("request without a CSRF token = %d, want 403", w.Code)
		}
	})

	t.Run("confirm from a foreign origin", func(t *testing.T) {
		t.Parallel()

		w := a.serve(t, accountCall{
			method: http.MethodPost, path: pageConfirm, site: "cross-site", origin: "https://evil.example.test",
			body: map[string]string{"token": "x"},
		})
		if w.Code != http.StatusForbidden {
			t.Errorf("confirm from a foreign origin = %d, want 403", w.Code)
		}
	})

	t.Run("confirm from a trusted origin", func(t *testing.T) {
		t.Parallel()

		w := a.serve(t, accountCall{
			method: http.MethodPost, path: pageConfirm, site: "cross-site", origin: webOrigin,
			body: map[string]string{"token": "x"},
		})
		if w.Code != http.StatusBadRequest || w.Header().Get("Access-Control-Allow-Origin") != webOrigin {
			t.Errorf("confirm from the web origin = %d, Allow-Origin %q, want 400 with CORS",
				w.Code, w.Header().Get("Access-Control-Allow-Origin"))
		}
		if w.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Error("the confirm route allows credentials, want none")
		}
	})

	t.Run("confirm with another method", func(t *testing.T) {
		t.Parallel()

		// A GET falls to the catch-all, which no route of the page claims.
		if w := a.serve(t, accountCall{method: http.MethodGet, path: pageConfirm}); w.Code != http.StatusNotFound {
			t.Errorf("GET confirm = %d, want 404", w.Code)
		}

		// An OPTIONS without CORS headers is not a preflight and is refused.
		if w := a.serve(t, accountCall{method: http.MethodOptions, path: pageConfirm}); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("OPTIONS confirm = %d, want 405", w.Code)
		}
	})
}

// A wrong password on the mail change spends the budget of the password
// change: both hold one limiter value.
func TestAccountPageMailChangeSharesTheWrongPasswordBudget(t *testing.T) {
	t.Parallel()
	a, clock := newAccountApp(t, true, 100)

	cookie := enrol(t, a, clock, acctLogin, nil, "")
	if cookie == nil {
		t.Fatal("the account has no session")
	}

	for i := range 5 {
		if w := requestMailChange(t, a, cookie, "fake-wrong-password-1", pageNewLogin); w.Code != http.StatusForbidden {
			t.Fatalf("wrong password %d = %d %s, want 403", i+1, w.Code, w.Body.String())
		}
	}

	w := a.serve(t, accountCall{
		method: http.MethodPost, path: accountPrefix + "/password", cookie: cookie, token: tokenOf(t, a, cookie),
		body: map[string]string{"current_password": acctPassword, "new_password": acctNew},
	})
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("password change after five wrong mail change passwords = %d, want 429", w.Code)
	}
}

func TestAccountPageInfoOverHTTP(t *testing.T) {
	t.Parallel()
	a, clock := newAccountApp(t, true, 100)

	cookie := enrol(t, a, clock, acctLogin, nil, "")
	if cookie == nil {
		t.Fatal("the account has no session")
	}

	t.Run("a signed in account", func(t *testing.T) {
		t.Parallel()

		w := a.serve(t, accountCall{method: http.MethodGet, path: accountPrefix + "/info", cookie: cookie})
		if w.Code != http.StatusOK {
			t.Fatalf("info = %d %s, want 200", w.Code, w.Body.String())
		}

		var got struct {
			Login       string `json:"login"`
			Password    bool   `json:"password"`
			HasPassword bool   `json:"has_password"`
			Email       bool   `json:"email"`
			Delete      bool   `json:"delete"`
			OIDC        struct {
				Enabled bool `json:"enabled"`
				Linked  bool `json:"linked"`
			} `json:"oidc"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("body %q: %v", w.Body.String(), err)
		}
		if got.Login != acctLogin || !got.Password || !got.HasPassword {
			t.Errorf("info = %+v, want the login with the password form on and a password", got)
		}
		if !got.Email {
			t.Errorf("info = %+v, want the mail change on", got)
		}
		if got.Delete {
			t.Errorf("info = %+v, want the deletion this example does not wire off", got)
		}
		if !got.OIDC.Enabled || got.OIDC.Linked {
			t.Errorf("info = %+v, want the OIDC link on and nothing linked", got)
		}
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}
	})

	t.Run("no session", func(t *testing.T) {
		t.Parallel()

		w := a.serve(t, accountCall{method: http.MethodGet, path: accountPrefix + "/info"})
		if w.Code != http.StatusUnauthorized {
			t.Errorf("info without a session = %d, want 401", w.Code)
		}
	})
}

// The password route and the account page hold one limiter. Five wrong
// passwords empty the budget under the key the page counts, and the sixth
// attempt is refused before it derives anything. The page logs a warning when
// it holds a limiter of its own, so the start of the app must log none.
func TestAccountPageSharesTheWrongPasswordBudget(t *testing.T) {
	t.Parallel()

	var startLog strings.Builder
	a, clock := newLoggedAccountApp(t, true, 100, &startLog)

	if strings.Contains(startLog.String(), "wrong password budget") {
		t.Errorf("the start of the app logged %q, want the account page on the shared limiter", startLog.String())
	}

	cookie := enrol(t, a, clock, acctLogin, nil, "")
	if cookie == nil {
		t.Fatal("the account has no session")
	}

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r.AddCookie(cookie)
	s, ok, err := a.sessions.Read(t.Context(), r)
	if err != nil || !ok {
		t.Fatalf("read session: %v, found %t", err, ok)
	}
	key := account.WrongPasswordKey(s.Subject)
	token := tokenOf(t, a, cookie)

	wrong := map[string]string{"current_password": "fake-wrong-password-1", "new_password": acctNew}
	call := accountCall{method: http.MethodPost, path: accountPrefix + "/password", cookie: cookie, token: token, body: wrong}

	if allowed, _ := a.accountLimiter.Peek(key); !allowed {
		t.Fatal("the budget is spent before any wrong password")
	}
	for i := range 5 {
		if w := a.serve(t, call); w.Code != http.StatusForbidden {
			t.Fatalf("wrong password %d = %d %s, want 403", i+1, w.Code, w.Body.String())
		}
	}
	if allowed, _ := a.accountLimiter.Peek(key); allowed {
		t.Error("the budget is not spent after five wrong passwords")
	}
	if w := a.serve(t, call); w.Code != http.StatusTooManyRequests {
		t.Errorf("sixth wrong password = %d, want 429", w.Code)
	}
}
