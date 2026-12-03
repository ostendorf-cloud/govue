// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/accounttest"
	"github.com/ostendorf-cloud/govue/account/page"
)

const (
	pageOIDCLink = accountPrefix + "/oidc/link"
	pageInfo     = accountPrefix + "/info"

	linkIssuer = "https://issuer.example.test"
)

// discoveryOnly is the identity provider of these tests. It serves the
// discovery document and nothing else, which is all the start of a login and
// the refusal of a callback need, and it never opens a socket.
type discoveryOnly struct{}

func (discoveryOnly) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()

	if r.URL.Path != "/.well-known/openid-configuration" {
		rec.WriteHeader(http.StatusNotFound)
	} else {
		rec.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(rec).Encode(map[string]string{
			"issuer":                 linkIssuer,
			"authorization_endpoint": linkIssuer + "/authorize",
			"token_endpoint":         linkIssuer + "/token",
			"jwks_uri":               linkIssuer + "/certs",
		})
	}

	resp := rec.Result()
	resp.Request = r

	return resp, nil
}

// browserCall is a request with any number of cookies, as a browser sends it.
func browserCall(t *testing.T, a *app, method, target, token string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()

	var body *strings.Reader
	if method == http.MethodPost {
		body = strings.NewReader("{}")
	} else {
		body = strings.NewReader("")
	}

	r := httptest.NewRequestWithContext(t.Context(), method, target, body)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("X-CSRF-Token", token)
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}

	w := httptest.NewRecorder()
	a.handler().ServeHTTP(w, r)

	return w
}

// loginCookieOf returns the live login cookie an answer set, or nil.
func loginCookieOf(a *app, w *httptest.ResponseRecorder) *http.Cookie {
	var last *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == a.loginCodec.LoginCookieName() {
			last = c
		}
	}
	if last == nil || last.Value == "" {
		return nil
	}

	return last
}

func TestMemoryLinks(t *testing.T) {
	t.Parallel()

	links := newMemoryLinks(nil)

	linked, err := links.Link(t.Context(), "acct-1", linkIssuer, "subject-1")
	if err != nil || !linked {
		t.Fatalf("first link = %t, %v, want true", linked, err)
	}

	if linked, _ := links.Link(t.Context(), "acct-1", linkIssuer, "subject-1"); !linked {
		t.Error("the same identity on the same account again = false, want true")
	}

	if linked, _ := links.Link(t.Context(), "acct-2", linkIssuer, "subject-1"); linked {
		t.Error("an identity held by another account = true, want false")
	}

	if linked, _ := links.Link(t.Context(), "acct-2", "https://other.example.test", "subject-1"); !linked {
		t.Error("the same subject under another issuer = false, want true: the identity is the pair")
	}

	if got, _ := links.Linked(t.Context(), "acct-1"); !got {
		t.Error("Linked of a linked account = false")
	}

	if got, _ := links.Linked(t.Context(), "acct-3"); got {
		t.Error("Linked of an account without a link = true")
	}
}

// Removing the account removes its links and only its links.
func TestMemoryLinksDropAccountLinks(t *testing.T) {
	t.Parallel()

	logins := newRenamedLogins(accounttest.NewMemoryStore(accounttest.MemoryConfig{}))
	links := newMemoryLinks(logins)

	gone, err := links.Register(t.Context(), account.Record{Login: "gone@example.test"}, linkIssuer, "subject-1")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	kept, err := links.Register(t.Context(), account.Record{Login: "kept@example.test"}, linkIssuer, "subject-2")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	if linked, err := links.Link(t.Context(), gone.ID, "https://other.example.test", "subject-1"); err != nil || !linked {
		t.Fatalf("second link = %t, %v, want true", linked, err)
	}

	if err := logins.remove(t.Context(), gone.ID); err != nil {
		t.Fatalf("remove: %v", err)
	}

	for _, issuer := range []string{linkIssuer, "https://other.example.test"} {
		if _, err := links.AccountOf(t.Context(), issuer, "subject-1"); !errors.Is(err, page.ErrNotFound) {
			t.Errorf("AccountOf at %s after the removal = %v, want ErrNotFound", issuer, err)
		}
	}

	if got, _ := links.Linked(t.Context(), gone.ID); got {
		t.Error("Linked of the removed account = true")
	}

	if _, err := links.AccountOf(t.Context(), linkIssuer, "subject-2"); err != nil {
		t.Errorf("AccountOf of the other account = %v, want it kept (%s)", err, kept.ID)
	}

	if _, err := links.Register(t.Context(), account.Record{Login: "gone@example.test"}, linkIssuer, "subject-1"); err != nil {
		t.Errorf("Register of the identity and the login after the removal = %v, want success", err)
	}
}

// Two logins that differ only in the case of an ASCII letter are one login.
func TestRenamedLoginsFoldTheCaseOfASCIILetters(t *testing.T) {
	t.Parallel()

	logins := newRenamedLogins(accounttest.NewMemoryStore(accounttest.MemoryConfig{}))

	rec, err := logins.Create(t.Context(), account.Record{Login: "Mixed@Example.test"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if _, err := logins.Create(t.Context(), account.Record{Login: "mixed@example.test"}); !errors.Is(err, account.ErrConflict) {
		t.Errorf("Create of a case variant = %v, want ErrConflict", err)
	}

	got, err := logins.FindByLogin(t.Context(), "MIXED@example.test")
	if err != nil || got.ID != rec.ID || got.Login != "Mixed@Example.test" {
		t.Errorf("FindByLogin of a case variant = %+v, %v, want the account with the login as stored", got, err)
	}

	if !logins.loginTaken("mixed@EXAMPLE.test") {
		t.Error("loginTaken of a case variant = false")
	}

	if _, err := logins.Create(t.Context(), account.Record{Login: "other@example.test"}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	// The Kelvin sign is a letter of its own, not the letter k.
	if _, err := logins.Create(t.Context(), account.Record{Login: "kprobe@example.test"}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	if logins.loginTaken("Kprobe@example.test") {
		t.Error("loginTaken of an address with the Kelvin sign = true")
	}

	if err := logins.setLogin(rec.ID, "Mixed@Example.test", "OTHER@example.test"); !errors.Is(err, page.ErrConflict) {
		t.Errorf("setLogin to a case variant of a held login = %v, want ErrConflict", err)
	}
}

// Of many first sign ins of one identity, exactly one creates an account.
func TestMemoryLinksRegisterOnceForOneIdentity(t *testing.T) {
	t.Parallel()

	logins := newRenamedLogins(accounttest.NewMemoryStore(accounttest.MemoryConfig{}))
	links := newMemoryLinks(logins)

	const racers = 16

	var (
		wg      sync.WaitGroup
		start   = make(chan struct{})
		created atomic.Int32
		refused atomic.Int32
	)

	for range racers {
		wg.Add(1)

		go func() {
			defer wg.Done()

			<-start

			_, err := links.Register(t.Context(), account.Record{Login: "race@example.test"}, linkIssuer, "subject-1")

			switch {
			case err == nil:
				created.Add(1)
			case errors.Is(err, page.ErrIdentityLinked):
				refused.Add(1)
			default:
				t.Errorf("Register: %v", err)
			}
		}()
	}

	close(start)
	wg.Wait()

	if created.Load() != 1 || refused.Load() != racers-1 {
		t.Errorf("created %d and refused %d, want 1 and %d", created.Load(), refused.Load(), racers-1)
	}

	got, err := links.AccountOf(t.Context(), linkIssuer, "subject-1")
	if err != nil || got.Login != "race@example.test" {
		t.Errorf("AccountOf = %+v, %v, want the account of the winner", got, err)
	}

	if _, err := links.Register(t.Context(), account.Record{Login: "race@example.test"}, linkIssuer, "subject-2"); !errors.Is(err, account.ErrConflict) {
		t.Errorf("Register of a taken login = %v, want account.ErrConflict", err)
	}
}

func TestAccountPageOIDCLinkStartOverHTTP(t *testing.T) {
	t.Parallel()
	a, clock := newAccountApp(t, true, 100)

	cookie := enrol(t, a, clock, acctLogin, nil, "")
	if cookie == nil {
		t.Fatal("the account has no session")
	}

	t.Run("a signed in account gets the provider address", func(t *testing.T) {
		t.Parallel()

		w := browserCall(t, a, http.MethodPost, pageOIDCLink, tokenOf(t, a, cookie), cookie)
		if w.Code != http.StatusOK {
			t.Fatalf("start = %d %s, want 200", w.Code, w.Body.String())
		}

		var got struct {
			Redirect string `json:"redirect"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("body %q: %v", w.Body.String(), err)
		}
		if !strings.HasPrefix(got.Redirect, linkIssuer+"/authorize?") {
			t.Errorf("redirect = %q, want the authorize address of the provider", got.Redirect)
		}
		if loginCookieOf(a, w) == nil {
			t.Error("start set no login cookie")
		}
	})

	t.Run("without a session", func(t *testing.T) {
		t.Parallel()

		w := browserCall(t, a, http.MethodPost, pageOIDCLink, "")
		if w.Code != http.StatusUnauthorized {
			t.Errorf("start without a session = %d, want 401", w.Code)
		}
		if loginCookieOf(a, w) != nil {
			t.Error("a refused start set a login cookie")
		}
	})

	t.Run("without a CSRF token", func(t *testing.T) {
		t.Parallel()

		if w := browserCall(t, a, http.MethodPost, pageOIDCLink, "", cookie); w.Code != http.StatusForbidden {
			t.Errorf("start without a CSRF token = %d, want 403", w.Code)
		}
	})

	t.Run("a bearer client", func(t *testing.T) {
		t.Parallel()

		w := a.serve(t, accountCall{
			method: http.MethodPost, path: pageOIDCLink, body: map[string]string{},
			authorization: "Bearer fake-device-token-1",
		})
		if w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden {
			t.Errorf("start by a bearer client = %d, want 401 or 403", w.Code)
		}
		if loginCookieOf(a, w) != nil {
			t.Error("a bearer client got a login cookie")
		}
	})
}

// The callback is one route for both flows. The login cookie decides: a login
// started by the account page goes to the link handlers and ends on the
// landing page, any other goes to the sign in as before.
func TestLoginCallbackChoosesByTheLoginCookie(t *testing.T) {
	t.Parallel()
	a, clock := newAccountApp(t, true, 100)

	cookie := enrol(t, a, clock, acctLogin, nil, "")
	if cookie == nil {
		t.Fatal("the account has no session")
	}

	t.Run("a link login ends on the landing page", func(t *testing.T) {
		t.Parallel()

		start := browserCall(t, a, http.MethodPost, pageOIDCLink, tokenOf(t, a, cookie), cookie)
		login := loginCookieOf(a, start)
		if login == nil {
			t.Fatalf("start = %d %s, want a login cookie", start.Code, start.Body.String())
		}

		// The provider refuses: no state, no code, an error.
		w := browserCall(t, a, http.MethodGet, "/login/callback?error=access_denied", "", cookie, login)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account?link=failed" {
			t.Errorf("callback = %d to %q, want 303 to /account?link=failed", w.Code, w.Header().Get("Location"))
		}
	})

	t.Run("a sign in login keeps the sign in", func(t *testing.T) {
		t.Parallel()

		start := browserCall(t, a, http.MethodGet, "/login", "")
		login := loginCookieOf(a, start)
		if login == nil {
			t.Fatalf("login = %d, want a login cookie", start.Code)
		}

		w := browserCall(t, a, http.MethodGet, "/login/callback?error=access_denied", "", login)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("callback = %d %s, want the 401 of the sign in", w.Code, w.Body.String())
		}
		if strings.Contains(w.Header().Get("Location"), "link=") {
			t.Errorf("a sign in callback redirected to %q", w.Header().Get("Location"))
		}
	})

	t.Run("without a login cookie", func(t *testing.T) {
		t.Parallel()

		w := browserCall(t, a, http.MethodGet, "/login/callback?error=access_denied", "")
		if w.Code != http.StatusUnauthorized {
			t.Errorf("callback without a cookie = %d, want 401", w.Code)
		}
	})
}

func TestAccountPageInfoReportsTheLink(t *testing.T) {
	t.Parallel()
	a, clock := newAccountApp(t, true, 100)

	cookie := enrol(t, a, clock, acctLogin, nil, "")
	if cookie == nil {
		t.Fatal("the account has no session")
	}

	read := func() (enabled, linked bool) {
		w := browserCall(t, a, http.MethodGet, pageInfo, "", cookie)
		if w.Code != http.StatusOK {
			t.Fatalf("info = %d %s, want 200", w.Code, w.Body.String())
		}

		var got struct {
			OIDC struct {
				Enabled bool `json:"enabled"`
				Linked  bool `json:"linked"`
			} `json:"oidc"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("body %q: %v", w.Body.String(), err)
		}

		return got.OIDC.Enabled, got.OIDC.Linked
	}

	if enabled, linked := read(); !enabled || linked {
		t.Errorf("info before a link = enabled %t, linked %t, want true and false", enabled, linked)
	}

	s, ok, err := a.sessions.Read(t.Context(), func() *http.Request {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		r.AddCookie(cookie)

		return r
	}())
	if err != nil || !ok {
		t.Fatalf("read session: %v, found %t", err, ok)
	}

	if linked, err := a.pageLinks.Link(t.Context(), s.Subject, linkIssuer, "subject-1"); err != nil || !linked {
		t.Fatalf("Link = %t, %v, want true", linked, err)
	}

	if enabled, linked := read(); !enabled || !linked {
		t.Errorf("info after a link = enabled %t, linked %t, want true and true", enabled, linked)
	}
}
