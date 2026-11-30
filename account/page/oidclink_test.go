// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/oidc"
)

// codeOf reads the error code of an api error answer.
func codeOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()

	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q is no error answer: %v", w.Body.String(), err)
	}

	return body.Error.Code
}

// assertNoLeak fails when a marker of a secret or a cause shows in text.
func assertNoLeak(t *testing.T, what, text string, extra ...string) {
	t.Helper()

	for _, marker := range append([]string{linkSubject, otherSubject, "marker-cause-text", "fake-code"}, extra...) {
		if strings.Contains(text, marker) {
			t.Errorf("%s holds %q", what, marker)
		}
	}
}

func TestOIDCLinkStart(t *testing.T) {
	t.Parallel()

	t.Run("a signed in session gets the provider address", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		w := f.startLink()
		if w.Code != http.StatusOK {
			t.Fatalf("start = %d %s, want 200", w.Code, w.Body.String())
		}

		var got map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || len(got) != 1 {
			t.Fatalf("body %q, want one key redirect: %v", w.Body.String(), err)
		}

		target, err := url.Parse(got["redirect"])
		if err != nil || target.Scheme != "https" || target.Host != "issuer.example.test" || target.Path != "/authorize" {
			t.Fatalf("redirect = %q, want the authorization endpoint of the provider", got["redirect"])
		}

		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}

		cookie := sentLoginCookie(w)
		if cookie == nil || cookie.MaxAge < 0 {
			t.Fatal("no login cookie was set")
		}

		login := f.decodeLogin(cookie)
		if !login.Link {
			t.Error("the login is no link login, want Link true")
		}
		if login.Next != "" {
			t.Errorf("Next = %q, want empty", login.Next)
		}
		if target.Query().Get("state") != login.State {
			t.Error("the state of the address is not the one of the cookie")
		}
	})

	t.Run("the cookie holds no account id", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		if w := f.startLink(); w.Code != http.StatusOK {
			t.Fatalf("start = %d, want 200", w.Code)
		}

		var fields map[string]any
		if err := json.Unmarshal(f.logins.last, &fields); err != nil {
			t.Fatalf("stored login %q: %v", f.logins.last, err)
		}

		for key := range fields {
			switch key {
			case "st", "no", "cv", "lk":
			default:
				t.Errorf("the login holds the field %q, want only state, nonce, verifier and lk", key)
			}
		}

		for _, value := range []string{accountA, fixLogin} {
			if strings.Contains(string(f.logins.last), value) {
				t.Errorf("the login holds %q", value)
			}
		}

		if fields["lk"] != true {
			t.Errorf("lk = %v, want true", fields["lk"])
		}
	})

	t.Run("no session", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)
		f.who = session{}

		w := f.startLink()
		if w.Code != http.StatusUnauthorized || codeOf(t, w) != api.CodeUnauthenticated {
			t.Errorf("start = %d %s, want 401 %s", w.Code, w.Body.String(), api.CodeUnauthenticated)
		}
		if sentLoginCookie(w) != nil {
			t.Error("a login cookie was set without a session")
		}
	})

	t.Run("session store down", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)
		f.who = session{err: errFake}

		w := f.startLink()
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("start = %d, want 503", w.Code)
		}

		assertNoLeak(t, "the answer", w.Body.String())

		if sentLoginCookie(w) != nil {
			t.Error("a login cookie was set without a session")
		}
	})

	for _, tc := range []struct {
		name string
		mod  func(*http.Request)
	}{
		{"bearer client", func(r *http.Request) { r.Header.Set("Authorization", "Bearer fake-device-token") }},
		{"bearer client with an empty token", func(r *http.Request) { r.Header.Set("Authorization", "Bearer ") }},
		{"two authorization headers", func(r *http.Request) {
			r.Header.Add("Authorization", "Bearer fake-device-token")
			r.Header.Add("Authorization", "Bearer fake-device-token")
		}},
	} {
		t.Run(tc.name+" is refused", func(t *testing.T) {
			t.Parallel()
			f := newLinkFixture(t)

			// The fake session is signed in, so only the header refuses.
			w := f.startLink(tc.mod)
			if w.Code != http.StatusForbidden || codeOf(t, w) != api.CodePermissionDenied {
				t.Errorf("start = %d %s, want 403 %s", w.Code, w.Body.String(), api.CodePermissionDenied)
			}
			if sentLoginCookie(w) != nil {
				t.Error("a bearer client got a login cookie")
			}
			if strings.Contains(w.Body.String(), "authorize") {
				t.Error("a bearer client got the provider address")
			}
		})
	}

	t.Run("a non bearer authorization header is no bearer client", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		w := f.startLink(func(r *http.Request) { r.Header.Set("Authorization", "Basic ZmFrZTpmYWtl") })
		if w.Code != http.StatusOK {
			t.Errorf("start = %d %s, want 200", w.Code, w.Body.String())
		}
	})

	t.Run("provider failure", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)
		f.idp.down = true

		w := f.startLink()
		if w.Code != http.StatusServiceUnavailable {
			t.Errorf("start = %d %s, want 503", w.Code, w.Body.String())
		}

		assertNoLeak(t, "the answer", w.Body.String(), "issuer.example.test")

		if c := sentLoginCookie(w); c != nil && c.MaxAge >= 0 {
			t.Error("the failed start left a login cookie")
		}
	})

	t.Run("a foreign origin is refused", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		w := f.startLink(func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", "cross-site")
			r.Header.Set("Origin", "https://evil.example.test")
		})
		if w.Code != http.StatusForbidden {
			t.Errorf("start = %d, want 403", w.Code)
		}
		if sentLoginCookie(w) != nil {
			t.Error("a foreign origin got a login cookie")
		}
	})

	t.Run("only POST", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		w := f.do(f.h.OIDCLink(), http.MethodGet, "/oidc/link", nil)
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("GET = %d, want 405", w.Code)
		}
	})

	t.Run("the body is strict", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		w := f.do(f.h.OIDCLink(), http.MethodPost, "/oidc/link", strings.NewReader(`{"account":"x"}`), asJSON)
		if w.Code != http.StatusBadRequest {
			t.Errorf("unknown field = %d, want 400", w.Code)
		}

		w = f.do(f.h.OIDCLink(), http.MethodPost, "/oidc/link", strings.NewReader("{}"))
		if w.Code != http.StatusUnsupportedMediaType {
			t.Errorf("no content type = %d, want 415", w.Code)
		}
	})

	t.Run("the control is off", func(t *testing.T) {
		t.Parallel()

		cfg := baseConfig(t, session{id: account.Identity{ID: accountA}, ok: true})

		h, err := New(cfg)
		if err != nil {
			t.Fatalf("New: %v", err)
		}

		w := serve(h.OIDCLink(), http.MethodPost)
		if w.Code != http.StatusNotFound {
			t.Errorf("start without the control = %d, want 404", w.Code)
		}

		if h.OIDCLinkHandlers() != nil {
			t.Error("OIDCLinkHandlers without the control is not nil")
		}
	})
}

// wantLanding asserts the one answer of a finished link: a redirect, no body
// worth reading, no cookie but the cleared login cookie.
func wantLanding(t *testing.T, w *httptest.ResponseRecorder, location string) {
	t.Helper()

	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != location {
		t.Fatalf("finish = %d to %q (%s), want 303 to %q", w.Code, w.Header().Get("Location"), w.Body.String(), location)
	}

	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}

	for _, c := range w.Result().Cookies() {
		if c.Name != loginCookie {
			t.Errorf("the finish set the cookie %q, want none but the login cookie", c.Name)
		}
	}

	if c := sentLoginCookie(w); c == nil || c.MaxAge >= 0 {
		t.Error("the login cookie is not cleared")
	}

	assertNoLeak(t, "the answer", w.Body.String()+w.Header().Get("Location"), idpIssuer)
}

func TestOIDCLinkFinish(t *testing.T) {
	t.Parallel()

	t.Run("links the identity to the account of the session", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		cookie, login := f.begin()
		wantLanding(t, f.finish(cookie, login, linkSubject), "/account?link=done")

		if len(f.links.calls) != 1 {
			t.Fatalf("Link was called %d times, want once", len(f.links.calls))
		}

		// Issuer from the provider, subject from the verified token, account
		// from the session.
		want := linkCall{id: accountA, issuer: f.provider.Issuer(), subject: linkSubject}
		if f.links.calls[0] != want {
			t.Errorf("Link call = %+v, want %+v", f.links.calls[0], want)
		}

		if linked, _ := f.links.Linked(t.Context(), accountA); !linked {
			t.Error("the account is not linked afterwards")
		}
	})

	t.Run("a repeat link of the same identity to the same account", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		for range 2 {
			cookie, login := f.begin()
			wantLanding(t, f.finish(cookie, login, linkSubject), "/account?link=done")
		}

		if len(f.links.calls) != 2 {
			t.Errorf("Link was called %d times, want twice", len(f.links.calls))
		}
	})

	t.Run("an identity of another account", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)
		f.links.hold(f.provider.Issuer(), linkSubject, accountB)

		cookie, login := f.begin()
		wantLanding(t, f.finish(cookie, login, linkSubject), "/account?link=failed")

		if got := f.links.ownerOf(f.provider.Issuer(), linkSubject); got != accountB {
			t.Errorf("the identity belongs to %q afterwards, want %q", got, accountB)
		}

		if linked, _ := f.links.Linked(t.Context(), accountA); linked {
			t.Error("the account of the session is linked to a taken identity")
		}
	})

	t.Run("the same subject of another issuer is another identity", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)
		f.links.hold("https://other-issuer.example.test", linkSubject, accountB)

		cookie, login := f.begin()
		wantLanding(t, f.finish(cookie, login, linkSubject), "/account?link=done")
	})

	t.Run("no session", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		cookie, login := f.begin()
		f.who = session{}

		wantLanding(t, f.finish(cookie, login, linkSubject), "/account?link=failed")

		if f.links.callCount() != 0 {
			t.Error("Link was called without a session")
		}
	})

	t.Run("session store down", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		cookie, login := f.begin()
		f.who = session{err: errFake}

		wantLanding(t, f.finish(cookie, login, linkSubject), "/account?link=failed")

		if f.links.callCount() != 0 {
			t.Error("Link was called without a session")
		}

		assertNoLeak(t, "the log", f.logs.String())
	})

	t.Run("the account comes from the session and not from the cookie", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		_, login := f.begin()

		// A cookie the page never wrote: a valid login that names another
		// account in every field a careless reader could pick it from.
		forged := forgedCookie(map[string]any{
			"st": login.State, "no": login.Nonce, "cv": login.Verifier, "lk": true,
			"account": accountB, "id": accountB, "sub": accountB, "ac": accountB,
		})

		wantLanding(t, f.finish(forged, login, linkSubject), "/account?link=done")

		if len(f.links.calls) != 1 || f.links.calls[0].id != accountA {
			t.Errorf("Link calls = %+v, want one for the account of the session %q", f.links.calls, accountA)
		}

		if got := f.links.ownerOf(f.provider.Issuer(), linkSubject); got != accountA {
			t.Errorf("the identity belongs to %q, want %q", got, accountA)
		}
	})

	t.Run("a finish for another session links the account of that session", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		cookie, login := f.begin()
		f.who = session{id: account.Identity{ID: accountB, Login: "bob@example.com"}, ok: true}

		wantLanding(t, f.finish(cookie, login, linkSubject), "/account?link=done")

		if got := f.links.ownerOf(f.provider.Issuer(), linkSubject); got != accountB {
			t.Errorf("the identity belongs to %q, want the account of the finishing session %q", got, accountB)
		}
	})

	t.Run("a store error", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)
		f.links.linkErr = errFake

		cookie, login := f.begin()
		wantLanding(t, f.finish(cookie, login, linkSubject), "/account?link=failed")

		assertNoLeak(t, "the log", f.logs.String(), idpIssuer)
	})

	t.Run("a subject the token lacks", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		// The handler never reaches Link with an empty subject, whatever the
		// provider verification lets through.
		// The request carries a link login and a session, so only the empty
		// subject can stop it.
		w := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		r.AddCookie(forgedCookie(map[string]any{"st": "fake-state", "lk": true}))

		err := f.h.linkSession(t.Context(), w, r, oidc.Identity{})
		if !errors.Is(err, errLinkNoSubject) || f.links.callCount() != 0 {
			t.Errorf("empty subject: error %v, Link calls %d, want an error and no call", err, f.links.callCount())
		}
	})

	t.Run("a sign in login does not link", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		_, login := f.begin()
		signIn := forgedCookie(map[string]any{"st": login.State, "no": login.Nonce, "cv": login.Verifier})

		wantLanding(t, f.finish(signIn, login, linkSubject), "/account?link=failed")

		if f.links.callCount() != 0 {
			t.Error("Link was called for a sign in login")
		}
	})

	t.Run("a token endpoint failure", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		cookie, login := f.begin()
		f.idp.tokenStatus = http.StatusInternalServerError

		wantLanding(t, f.finish(cookie, login, linkSubject), "/account?link=failed")

		if f.links.callCount() != 0 {
			t.Error("Link was called after a failed exchange")
		}

		assertNoLeak(t, "the log", f.logs.String(), idpIssuer)
	})

	t.Run("a provider that refuses", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		cookie, login := f.begin()
		target := "/login/callback?" + url.Values{"state": {login.State}, "error": {"access_denied"}}.Encode()

		w := f.do(f.h.OIDCLinkHandlers().Callback(), http.MethodGet, target, nil, func(r *http.Request) { r.AddCookie(cookie) })
		wantLanding(t, w, "/account?link=failed")

		if f.links.callCount() != 0 {
			t.Error("Link was called after the provider refused")
		}
	})

	t.Run("a state that is not the login's", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		cookie, login := f.begin()
		login.State = "fake-state-of-another-login"

		wantLanding(t, f.finish(cookie, login, linkSubject), "/account?link=failed")

		if f.links.callCount() != 0 {
			t.Error("Link was called for a foreign state")
		}
	})

	t.Run("no login cookie", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		_, login := f.begin()
		f.idp.issue(linkSubject, login.Nonce)

		target := "/login/callback?" + url.Values{"state": {login.State}, "code": {"fake-code"}}.Encode()
		w := f.do(f.h.OIDCLinkHandlers().Callback(), http.MethodGet, target, nil)
		wantLanding(t, w, "/account?link=failed")

		if f.links.callCount() != 0 {
			t.Error("Link was called without a login")
		}
	})

	t.Run("the login is single use", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		cookie, login := f.begin()
		wantLanding(t, f.finish(cookie, login, linkSubject), "/account?link=done")

		// The real codec refuses the replayed cookie, since the browser dropped
		// it. A browser that kept it sends it again: the fake of the codec is
		// not single use, so the replay is checked by the missing cookie.
		w := f.do(f.h.OIDCLinkHandlers().Callback(), http.MethodGet,
			"/login/callback?state="+login.State+"&code=fake-code", nil)
		wantLanding(t, w, "/account?link=failed")
	})

	t.Run("the landing path of the site", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct{ landing, done, failed string }{
			{"/settings/account", "/settings/account?link=done", "/settings/account?link=failed"},
			{"/account?tab=security", "/account?link=done&tab=security", "/account?link=failed&tab=security"},
		} {
			f := newLinkFixture(t, func(c *Config) { c.OIDC.Landing = tc.landing })

			cookie, login := f.begin()
			wantLanding(t, f.finish(cookie, login, linkSubject), tc.done)

			f.links.linkErr = errFake

			cookie, login = f.begin()
			wantLanding(t, f.finish(cookie, login, otherSubject), tc.failed)
		}
	})

	t.Run("a start session error never reaches the answer", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		cookie, login := f.begin()
		f.links.linkErr = errFake

		w := f.finish(cookie, login, linkSubject)
		wantLanding(t, w, "/account?link=failed")
		assertNoLeak(t, "the body", w.Body.String())
	})
}
