// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package oidc

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/govue/logging"
	"github.com/ostendorf-cloud/govue/session"
)

// setFixture is two providers behind one login cookie, each with its own fake
// identity provider, like a site that offers two buttons.
type setFixture struct {
	fakes    map[string]*idp
	codec    *session.Codec
	handlers *SetHandlers

	started []Identity
	errs    []error
	logs    bytes.Buffer
}

func newSetFixture(t *testing.T) *setFixture {
	t.Helper()

	f := &setFixture{fakes: map[string]*idp{"keycloak": newIDP(t), "example-cloud": newIDP(t)}}

	var configs []ProviderConfig
	for _, name := range []string{"keycloak", "example-cloud"} {
		configs = append(configs, ProviderConfig{
			Name: name,
			Config: Config{
				Issuer:       testIssuer,
				ClientID:     testClientID,
				ClientSecret: "a client secret",
				RedirectURL:  "https://catalogue.example.test" + CallbackPath(name),
				Scopes:       []string{"openid", "profile", "email", "groups"},
				HTTPClient:   f.fakes[name].client(),
				Now:          fixed(testNow),
			},
		})
	}
	set, err := NewSet(configs...)
	if err != nil {
		t.Fatalf("NewSet: %v", err)
	}

	f.codec, err = session.NewCodec(session.CodecConfig{
		Key: []byte("a codec signing key of at least thirty two bytes"),
		Now: fixed(testNow),
	})
	if err != nil {
		t.Fatalf("NewCodec: %v", err)
	}
	f.handlers, err = NewSetHandlers(set, SetHandlerConfig{
		Logins: f.codec,
		StartSession: func(_ context.Context, _ http.ResponseWriter, _ *http.Request, id Identity) error {
			f.started = append(f.started, id)
			return nil
		},
		OnError: func(w http.ResponseWriter, _ *http.Request, err error) {
			f.errs = append(f.errs, err)
			http.Error(w, "refused", http.StatusBadRequest)
		},
	})
	if err != nil {
		t.Fatalf("NewSetHandlers: %v", err)
	}
	return f
}

func (f *setFixture) get(handler http.Handler, target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	ctx := logging.NewContext(context.Background(), logging.New(&f.logs, slog.LevelDebug))
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func (f *setFixture) startLogin(t *testing.T, name string) (*http.Cookie, Login) {
	t.Helper()

	rec := f.get(f.handlers.Login(name), LoginPath(name))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login %s: status = %d, want %d", name, rec.Code, http.StatusSeeOther)
	}
	cookie := loginCookieOf(t, rec, f.codec.LoginCookieName())
	var login Login
	if err := f.codec.Decode(cookie.Value, &login); err != nil {
		t.Fatalf("the login cookie does not decode: %v", err)
	}
	return cookie, login
}

// callback sends a login cookie to the callback of name, with the fake of that
// provider ready to sign a token for the login's nonce.
func (f *setFixture) callback(t *testing.T, name string, cookie *http.Cookie, login Login, state string) *httptest.ResponseRecorder {
	t.Helper()

	fake := f.fakes[name]
	fake.idToken = sign(t, fake.key, "RS256", fake.kid, defaultClaims(testNow, login.Nonce))
	query := url.Values{"state": {state}, "code": {"the-code"}}
	return f.get(f.handlers.Callback(name), CallbackPath(name)+"?"+query.Encode(), cookie)
}

func TestSetLoginBindsTheLoginToTheProvider(t *testing.T) {
	f := newSetFixture(t)

	for _, name := range []string{"keycloak", "example-cloud"} {
		_, login := f.startLogin(t, name)
		if login.Provider != name {
			t.Errorf("login of %s carries provider %q", name, login.Provider)
		}
	}
}

func TestSetCallbackFinishesTheLoginOfItsOwnProvider(t *testing.T) {
	f := newSetFixture(t)

	for _, name := range []string{"keycloak", "example-cloud"} {
		cookie, login := f.startLogin(t, name)
		rec := f.callback(t, name, cookie, login, login.State)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("%s: status = %d, want %d", name, rec.Code, http.StatusSeeOther)
		}
	}
	if len(f.started) != 2 {
		t.Fatalf("StartSession was called %d times, want 2", len(f.started))
	}
	for _, id := range f.started {
		if id.Issuer != testIssuer {
			t.Errorf("identity issuer = %q, want the canonical issuer of the provider", id.Issuer)
		}
	}
	for name, fake := range f.fakes {
		if len(fake.tokenForms) != 1 {
			t.Errorf("%s answered %d token requests, want 1", name, len(fake.tokenForms))
		}
	}
}

// TestSetCallbackRefusesTheLoginOfAnotherProvider is the property the login
// cookie cannot give alone: both logins are signed by the same key and the
// state of one is valid, but it must not finish at the callback of the other.
func TestSetCallbackRefusesTheLoginOfAnotherProvider(t *testing.T) {
	cases := []struct{ started, reached string }{
		{"example-cloud", "keycloak"},
		{"keycloak", "example-cloud"},
	}
	for _, tc := range cases {
		t.Run(tc.started+" at "+tc.reached, func(t *testing.T) {
			f := newSetFixture(t)
			cookie, login := f.startLogin(t, tc.started)

			// The state is the right one for this cookie, as an attacker who
			// controls the query string and holds the cookie would send it.
			rec := f.callback(t, tc.reached, cookie, login, login.State)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
			}
			if len(f.errs) != 1 || !errors.Is(f.errs[0], ErrLogin) {
				t.Errorf("errors = %v, want one ErrLogin", f.errs)
			}
			if len(f.started) != 0 {
				t.Error("a session was started from the login of another provider")
			}
			// The provider was never asked: no code reached the wrong token
			// endpoint and no key of it was used.
			for name, fake := range f.fakes {
				if len(fake.tokenForms) != 0 {
					t.Errorf("%s answered %d token requests, want none", name, len(fake.tokenForms))
				}
			}
			if !strings.Contains(f.logs.String(), "another provider") {
				t.Errorf("the log does not say why the login was refused: %s", f.logs.String())
			}
		})
	}
}

func TestSetCallbackRefusesALoginWithoutAProvider(t *testing.T) {
	f := newSetFixture(t)
	_, login := f.startLogin(t, "keycloak")

	// A cookie of a release before the name existed, or of a handler without
	// one.
	login.Provider = ""
	rec := httptest.NewRecorder()
	if err := f.codec.SetLoginCookie(rec, login); err != nil {
		t.Fatal(err)
	}
	cookie := loginCookieOf(t, rec, f.codec.LoginCookieName())

	got := f.callback(t, "keycloak", cookie, login, login.State)
	if got.Code != http.StatusBadRequest || len(f.started) != 0 {
		t.Errorf("status = %d, sessions = %d, want a refusal", got.Code, len(f.started))
	}
}

func TestHandlersWithoutANameRefuseALoginOfAProvider(t *testing.T) {
	f := newHandlerFixture(t, nil)
	_, login := f.startLogin(t, "/auth/login")

	login.Provider = "keycloak"
	set := httptest.NewRecorder()
	if err := f.codec.SetLoginCookie(set, login); err != nil {
		t.Fatal(err)
	}
	cookie := loginCookieOf(t, set, f.codec.LoginCookieName())

	rec := f.callback(t, cookie, login, url.Values{"state": {login.State}, "code": {"the-code"}})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if len(f.started) != 0 || len(f.fake.tokenForms) != 0 {
		t.Error("the single provider callback finished the login of a named provider")
	}
}

func TestHandlersWithoutANameWriteNoProvider(t *testing.T) {
	f := newHandlerFixture(t, nil)
	cookie, login := f.startLogin(t, "/auth/login")
	if login.Provider != "" {
		t.Errorf("provider = %q, want none: the cookie of a single provider stays as it was", login.Provider)
	}
	// "pv" is omitted, so the cookie of a deployment without a set is the same
	// bytes as before the field existed.
	if rec := f.callback(t, cookie, login, url.Values{"state": {login.State}, "code": {"the-code"}}); rec.Code != http.StatusSeeOther {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusSeeOther)
	}
}

func TestSetHandlersAnswer404ForAnUnknownName(t *testing.T) {
	f := newSetFixture(t)

	for _, handler := range []http.Handler{f.handlers.Login("gitea"), f.handlers.Callback("gitea")} {
		if rec := f.get(handler, "/login/gitea"); rec.Code != http.StatusNotFound {
			t.Errorf("status = %d, want 404", rec.Code)
		}
	}
	if _, ok := f.handlers.Handlers("gitea"); ok {
		t.Error("Handlers found an unknown name")
	}
	if _, ok := f.handlers.Handlers("keycloak"); !ok {
		t.Error("Handlers did not find a configured name")
	}
	var none *SetHandlers
	if _, ok := none.Handlers("keycloak"); ok {
		t.Error("a nil SetHandlers found a name")
	}
}

func TestNewSetHandlersNeedsAProviderAndTheFieldsOfHandlers(t *testing.T) {
	set, err := NewSet(exampleConfig("keycloak", ""))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := NewSetHandlers(nil, SetHandlerConfig{}); err == nil {
		t.Error("a nil set was accepted")
	}
	if _, err := NewSetHandlers(&Set{}, SetHandlerConfig{}); err == nil {
		t.Error("an empty set was accepted")
	}
	_, err = NewSetHandlers(set, SetHandlerConfig{})
	if err == nil || !strings.Contains(err.Error(), "login store") || !strings.Contains(err.Error(), "start session") {
		t.Errorf("error = %v, want the missing fields named", err)
	}
}

func TestNewHandlersRefusesAnInvalidName(t *testing.T) {
	f := newHandlerFixture(t, nil)
	_, err := NewHandlers(HandlerConfig{
		Provider: f.provider, Name: "Bad_Name-sentinel", Logins: f.codec,
		StartSession: func(context.Context, http.ResponseWriter, *http.Request, Identity) error { return nil },
	})
	if err == nil {
		t.Fatal("an invalid name was accepted")
	}
	if strings.Contains(err.Error(), "Bad_Name-sentinel") {
		t.Errorf("the error quotes the name: %v", err)
	}
}

func TestIdentityNamesTheIssuer(t *testing.T) {
	f := newHandlerFixture(t, nil)
	cookie, login := f.startLogin(t, "/auth/login")
	f.callback(t, cookie, login, url.Values{"state": {login.State}, "code": {"the-code"}})

	if len(f.started) != 1 || f.started[0].Issuer != testIssuer {
		t.Fatalf("identities = %+v, want one with the issuer %q", f.started, testIssuer)
	}
}
