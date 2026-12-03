// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/oidc"
)

// Two providers with their own issuers, so an identity of one is a different
// identity from the one with the same subject at the other.
const (
	issuerKeycloak = "https://keycloak.example.test"
	issuerCloud    = "https://cloud.example.test"
)

// setLinkFixture is the page with the OIDC link on and two providers, each
// with its own fake identity provider.
type setLinkFixture struct {
	*linkFixture

	idps map[string]*linkIDP
	set  *oidc.Set
}

func newSetLinkFixture(t *testing.T, names ...string) *setLinkFixture {
	t.Helper()

	if len(names) == 0 {
		names = []string{"keycloak", "example-cloud"}
	}

	issuers := map[string]string{"keycloak": issuerKeycloak, "example-cloud": issuerCloud}
	links := newMemLinks()
	logins := &cookieLogins{}
	sf := &setLinkFixture{idps: map[string]*linkIDP{}}

	var configs []oidc.ProviderConfig
	for _, name := range names {
		idp := &linkIDP{t: t, issuer: issuers[name]}
		sf.idps[name] = idp

		configs = append(configs, oidc.ProviderConfig{
			Name:  name,
			Label: "Sign in with " + name,
			Config: oidc.Config{
				Issuer:       issuers[name],
				ClientID:     idpClientID,
				ClientSecret: "fake-client-secret",
				RedirectURL:  "https://app.example.test" + oidc.CallbackPath(name),
				HTTPClient:   &http.Client{Transport: idp},
				Now:          func() time.Time { return idpNow },
			},
		})
	}

	set, err := oidc.NewSet(configs...)
	if err != nil {
		t.Fatalf("oidc.NewSet: %v", err)
	}

	sf.set = set
	sf.linkFixture = newLinkFixture(t, func(c *Config) {
		c.OIDC = &OIDCConfig{Providers: set, Logins: logins, Links: links}
	})
	sf.links = links
	sf.logins = logins

	return sf
}

// startFor posts a link start for the provider called name.
func (f *setLinkFixture) startFor(name string) *httptest.ResponseRecorder {
	f.t.Helper()

	body, err := json.Marshal(map[string]string{"provider": name})
	if err != nil {
		f.t.Fatal(err)
	}

	return f.do(f.h.OIDCLink(), http.MethodPost, "/oidc/link", strings.NewReader(string(body)), asJSON)
}

// beginAt runs a link start for name and returns its login cookie and login.
func (f *setLinkFixture) beginAt(name string) (*http.Cookie, oidc.Login) {
	f.t.Helper()

	rec := f.startFor(name)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("start at %s = %d %s, want 200", name, rec.Code, rec.Body.String())
	}

	cookie := sentLoginCookie(rec)
	if cookie == nil || cookie.MaxAge < 0 {
		f.t.Fatal("the start set no login cookie")
	}

	return cookie, f.decodeLogin(cookie)
}

// finishAt serves the callback of the provider called reached for a login
// cookie, with the provider ready to answer a token for linkSubject.
func (f *setLinkFixture) finishAt(reached string, cookie *http.Cookie, login oidc.Login) *httptest.ResponseRecorder {
	f.t.Helper()

	f.idps[reached].issue(linkSubject, login.Nonce)

	target := oidc.CallbackPath(reached) + "?" + url.Values{"state": {login.State}, "code": {"fake-code"}}.Encode()

	return f.do(f.h.OIDCLinkSetHandlers().Callback(reached), http.MethodGet, target, nil, func(r *http.Request) { r.AddCookie(cookie) })
}

func (f *setLinkFixture) tokenCalls() map[string]int {
	out := map[string]int{}

	for name, idp := range f.idps {
		idp.mu.Lock()
		out[name] = idp.tokenCalls
		idp.mu.Unlock()
	}

	return out
}

func TestOIDCLinkSetStart(t *testing.T) {
	t.Parallel()

	t.Run("each provider gets its own address and binds the login to its name", func(t *testing.T) {
		t.Parallel()
		f := newSetLinkFixture(t)

		for name, issuer := range map[string]string{"keycloak": issuerKeycloak, "example-cloud": issuerCloud} {
			rec := f.startFor(name)
			if rec.Code != http.StatusOK {
				t.Fatalf("start at %s = %d %s, want 200", name, rec.Code, rec.Body.String())
			}

			var got map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("body %q: %v", rec.Body.String(), err)
			}

			if !strings.HasPrefix(got["redirect"], issuer+"/authorize?") {
				t.Errorf("start at %s redirects to %q, want the authorization endpoint of its own issuer", name, got["redirect"])
			}

			login := f.decodeLogin(sentLoginCookie(rec))
			if !login.Link || login.Provider != name {
				t.Errorf("login = link %v provider %q, want a link login of %q", login.Link, login.Provider, name)
			}
		}
	})

	t.Run("a name that is no provider is a 400 and sets no cookie", func(t *testing.T) {
		t.Parallel()
		f := newSetLinkFixture(t)

		for _, name := range []string{"gitea", "Keycloak", "callback", "../keycloak"} {
			rec := f.startFor(name)
			if rec.Code != http.StatusBadRequest || codeOf(t, rec) != "invalid_argument" {
				t.Errorf("start at %q = %d %s, want 400 invalid_argument", name, rec.Code, rec.Body.String())
			}

			if sentLoginCookie(rec) != nil {
				t.Errorf("start at %q set a login cookie", name)
			}

			if strings.Contains(rec.Body.String(), name) {
				t.Errorf("the answer for %q quotes the name", name)
			}
		}
	})

	t.Run("no name with several providers is a 400", func(t *testing.T) {
		t.Parallel()
		f := newSetLinkFixture(t)

		rec := f.startLink()
		if rec.Code != http.StatusBadRequest || codeOf(t, rec) != "invalid_argument" {
			t.Fatalf("start = %d %s, want 400 invalid_argument", rec.Code, rec.Body.String())
		}

		if sentLoginCookie(rec) != nil {
			t.Error("the refused start set a login cookie")
		}
	})

	t.Run("no name with one provider picks it", func(t *testing.T) {
		t.Parallel()
		f := newSetLinkFixture(t, "keycloak")

		rec := f.startLink()
		if rec.Code != http.StatusOK {
			t.Fatalf("start = %d %s, want 200", rec.Code, rec.Body.String())
		}

		if got := f.decodeLogin(sentLoginCookie(rec)).Provider; got != "keycloak" {
			t.Errorf("provider = %q, want keycloak", got)
		}
	})

	t.Run("a single provider site takes no name", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		rec := f.do(f.h.OIDCLink(), http.MethodPost, "/oidc/link", strings.NewReader(`{"provider":"keycloak"}`), asJSON)
		if rec.Code != http.StatusBadRequest || codeOf(t, rec) != "invalid_argument" {
			t.Fatalf("start = %d %s, want 400 invalid_argument", rec.Code, rec.Body.String())
		}

		// The old body still works and writes no name.
		cookie, login := f.begin()
		if login.Provider != "" || strings.Contains(string(f.logins.last), `"pv"`) {
			t.Errorf("a single provider login carries a provider: %s", f.logins.last)
		}

		if cookie == nil {
			t.Fatal("no cookie")
		}
	})
}

func TestOIDCLinkSetInfo(t *testing.T) {
	t.Parallel()

	t.Run("names the providers in the order of the set", func(t *testing.T) {
		t.Parallel()
		f := newSetLinkFixture(t)

		rec := f.do(f.h.Info(), http.MethodGet, "/info", nil)

		var got struct {
			OIDC struct {
				Enabled   bool `json:"enabled"`
				Linked    bool `json:"linked"`
				Providers []struct {
					Name  string `json:"name"`
					Label string `json:"label"`
				} `json:"providers"`
			} `json:"oidc"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("body %q: %v", rec.Body.String(), err)
		}

		if !got.OIDC.Enabled || got.OIDC.Linked || len(got.OIDC.Providers) != 2 {
			t.Fatalf("oidc = %+v, want enabled, not linked and two providers", got.OIDC)
		}

		want := [][2]string{{"keycloak", "Sign in with keycloak"}, {"example-cloud", "Sign in with example-cloud"}}
		for i, p := range got.OIDC.Providers {
			if p.Name != want[i][0] || p.Label != want[i][1] {
				t.Errorf("provider %d = %+v, want %v", i, p, want[i])
			}
		}

		// Nothing of the configuration beyond name and label.
		assertNoLeak(t, "the info answer", rec.Body.String(), issuerKeycloak, issuerCloud, idpClientID, "fake-client-secret")
	})

	t.Run("a single provider site lists none", func(t *testing.T) {
		t.Parallel()
		f := newLinkFixture(t)

		rec := f.do(f.h.Info(), http.MethodGet, "/info", nil)
		if strings.Contains(rec.Body.String(), "providers") {
			t.Errorf("the info answer %s names providers, want the old shape", rec.Body.String())
		}
	})
}

func TestOIDCLinkSetFinish(t *testing.T) {
	t.Parallel()

	t.Run("links the identity under the issuer of the provider that verified it", func(t *testing.T) {
		t.Parallel()
		f := newSetLinkFixture(t)

		for name, issuer := range map[string]string{"keycloak": issuerKeycloak, "example-cloud": issuerCloud} {
			cookie, login := f.beginAt(name)
			wantLanding(t, f.finishAt(name, cookie, login), "/account?link=done")

			if got := f.links.ownerOf(issuer); got != accountA {
				t.Errorf("owner of the identity at %s = %q, want %q", name, got, accountA)
			}
		}

		if len(f.links.calls) != 2 || f.links.calls[0].issuer == f.links.calls[1].issuer {
			t.Errorf("Link calls = %+v, want two with different issuers", f.links.calls)
		}
	})

	t.Run("an identity held by another account is refused per provider", func(t *testing.T) {
		t.Parallel()
		f := newSetLinkFixture(t)

		f.links.hold(issuerCloud, linkSubject, accountB)

		cookie, login := f.beginAt("example-cloud")
		wantLanding(t, f.finishAt("example-cloud", cookie, login), "/account?link=failed")

		if got := f.links.ownerOf(issuerCloud); got != accountB {
			t.Errorf("owner = %q, want %q to keep the identity", got, accountB)
		}

		if !strings.Contains(f.logs.String(), "belongs to another account") {
			t.Errorf("the log does not name the refusal: %s", f.logs.String())
		}

		// The same subject at the other provider is another identity.
		cookie, login = f.beginAt("keycloak")
		wantLanding(t, f.finishAt("keycloak", cookie, login), "/account?link=done")

		if got := f.links.ownerOf(issuerKeycloak); got != accountA {
			t.Errorf("owner at keycloak = %q, want %q", got, accountA)
		}
	})

	t.Run("a link started at one provider never finishes at another", func(t *testing.T) {
		t.Parallel()

		for _, tc := range []struct{ started, reached string }{
			{"keycloak", "example-cloud"},
			{"example-cloud", "keycloak"},
		} {
			f := newSetLinkFixture(t)

			cookie, login := f.beginAt(tc.started)
			wantLanding(t, f.finishAt(tc.reached, cookie, login), "/account?link=failed")

			if f.links.callCount() != 0 {
				t.Errorf("%s at %s: the identity was linked", tc.started, tc.reached)
			}

			for name, calls := range f.tokenCalls() {
				if calls != 0 {
					t.Errorf("%s at %s: %s answered %d token requests, want none", tc.started, tc.reached, name, calls)
				}
			}

			if !strings.Contains(f.logs.String(), "another provider") {
				t.Errorf("%s at %s: the log does not say why: %s", tc.started, tc.reached, f.logs.String())
			}
		}
	})

	t.Run("a login without a provider name is refused at a named callback", func(t *testing.T) {
		t.Parallel()
		f := newSetLinkFixture(t)

		_, login := f.beginAt("keycloak")
		forged := forgedCookie(map[string]any{"st": login.State, "no": login.Nonce, "cv": "verifier", "lk": true})

		wantLanding(t, f.finishAt("keycloak", forged, login), "/account?link=failed")

		if f.links.callCount() != 0 {
			t.Error("a login without a provider was linked")
		}
	})

	t.Run("a sign in login never links", func(t *testing.T) {
		t.Parallel()
		f := newSetLinkFixture(t)

		_, login := f.beginAt("keycloak")
		forged := forgedCookie(map[string]any{"st": login.State, "no": login.Nonce, "cv": "verifier", "pv": "keycloak"})

		wantLanding(t, f.finishAt("keycloak", forged, login), "/account?link=failed")

		if f.links.callCount() != 0 {
			t.Error("a sign in login was linked")
		}
	})
}

func TestOIDCLinkSetHandlersAndConfig(t *testing.T) {
	t.Parallel()

	t.Run("the finish of the other mode is nil", func(t *testing.T) {
		t.Parallel()

		set := newSetLinkFixture(t)
		if set.h.OIDCLinkHandlers() != nil || set.h.OIDCLinkSetHandlers() == nil {
			t.Error("a set site has OIDCLinkHandlers or lacks OIDCLinkSetHandlers")
		}

		single := newLinkFixture(t)
		if single.h.OIDCLinkSetHandlers() != nil || single.h.OIDCLinkHandlers() == nil {
			t.Error("a single provider site has OIDCLinkSetHandlers or lacks OIDCLinkHandlers")
		}
	})

	t.Run("a callback of an unknown name answers 404", func(t *testing.T) {
		t.Parallel()
		f := newSetLinkFixture(t)

		rec := f.do(f.h.OIDCLinkSetHandlers().Callback("gitea"), http.MethodGet, "/login/gitea/callback", nil)
		if rec.Code != http.StatusNotFound {
			t.Errorf("status = %d, want 404", rec.Code)
		}
	})

	t.Run("New refuses both modes together and an empty set", func(t *testing.T) {
		t.Parallel()
		f := newSetLinkFixture(t)

		cfg := baseConfig(t, session{})
		cfg.OIDC = &OIDCConfig{Provider: newProvider(t), Providers: f.set, Logins: &cookieLogins{}, Links: newMemLinks()}

		if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "Config.OIDC.Provider and Config.OIDC.Providers") {
			t.Errorf("New with both = %v, want the conflict named", err)
		}

		cfg.OIDC = &OIDCConfig{Providers: &oidc.Set{}, Logins: &cookieLogins{}, Links: newMemLinks()}

		if _, err := New(cfg); err == nil || !strings.Contains(err.Error(), "Config.OIDC.Provider or Config.OIDC.Providers") {
			t.Errorf("New with an empty set = %v, want the missing provider named", err)
		}
	})
}
