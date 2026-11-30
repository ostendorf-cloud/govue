// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/govue/account"
)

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
		if got.Email || got.Delete || got.OIDC.Enabled || got.OIDC.Linked {
			t.Errorf("info = %+v, want the controls this example does not wire off", got)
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
