// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/page"
	"github.com/ostendorf-cloud/govue/logging"
	"github.com/ostendorf-cloud/govue/session"
)

const (
	keycloakIssuer = "https://keycloak.example.test"
	cloudIssuer    = "https://cloud.example.test"
)

// hostDiscovery is the identity provider of the two provider tests. Every host
// serves its own discovery document and nothing else, and the token requests
// are counted: a refused callback must make none.
type hostDiscovery struct {
	tokenCalls *atomic.Int32
}

func (h hostDiscovery) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	issuer := "https://" + r.URL.Host

	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		rec.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(rec).Encode(map[string]string{
			"issuer":                 issuer,
			"authorization_endpoint": issuer + "/authorize",
			"token_endpoint":         issuer + "/token",
			"jwks_uri":               issuer + "/certs",
		})
	case "/token":
		h.tokenCalls.Add(1)
		rec.WriteHeader(http.StatusBadRequest)
	default:
		rec.WriteHeader(http.StatusNotFound)
	}

	resp := rec.Result()
	resp.Request = r

	return resp, nil
}

// setEnv is testEnv with two providers instead of the single provider
// variables. The base URL builds both redirect URLs.
func setEnv(t *testing.T) map[string]string {
	t.Helper()

	env := testEnv(t, 1000)
	for _, key := range []string{"OIDC_ISSUER", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URL"} {
		delete(env, key)
	}

	env["AUTH_RATE_LIMIT_BURST"] = "100"
	env["ALLOW_SIGNUP"] = "true"
	env["OIDC_PROVIDERS"] = "keycloak,example-cloud"
	env["OIDC_REDIRECT_BASE_URL"] = "https://app.example.test"
	env["OIDC_KEYCLOAK_ISSUER"] = keycloakIssuer
	env["OIDC_KEYCLOAK_CLIENT_ID"] = "example-keycloak-client"
	env["OIDC_KEYCLOAK_CLIENT_SECRET"] = "example-keycloak-secret"
	env["OIDC_KEYCLOAK_NAME"] = "Sign in with Keycloak"
	env["OIDC_EXAMPLE_CLOUD_ISSUER"] = cloudIssuer
	env["OIDC_EXAMPLE_CLOUD_CLIENT_ID"] = "example-cloud-client"
	env["OIDC_EXAMPLE_CLOUD_CLIENT_SECRET"] = "example-cloud-secret"
	env["OIDC_EXAMPLE_CLOUD_NAME"] = "Sign in with Example Cloud"

	return env
}

// newSetApp is an app with the two providers of setEnv.
func newSetApp(t *testing.T) (*app, *testClock, *atomic.Int32) {
	t.Helper()

	tokens := &atomic.Int32{}
	a, clock := newSetAppOver(t, hostDiscovery{tokenCalls: tokens})

	return a, clock, tokens
}

// newSetAppOver is an app with the two providers of setEnv, talking to the
// providers through the given transport.
func newSetAppOver(t *testing.T, transport http.RoundTripper) (*app, *testClock) {
	t.Helper()

	return newSetAppEnv(t, transport, nil)
}

// newSetAppEnv is newSetAppOver with a change to the environment of the
// application, for a test that needs another setting.
func newSetAppEnv(t *testing.T, transport http.RoundTripper, change func(env map[string]string)) (*app, *testClock) {
	t.Helper()

	env := setEnv(t)
	if change != nil {
		change(env)
	}

	cfg, err := loadConfig(func(key string) string { return env[key] })
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}

	clock := &testClock{now: time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)}
	cfg.now = clock.Now

	cfg.oidcHTTP = &http.Client{Transport: transport}

	a, err := newApp(cfg, logging.New(&strings.Builder{}, cfg.logLevel))
	if err != nil {
		t.Fatalf("newApp: %v", err)
	}

	return a, clock
}

// signingProviders is the two identity providers of the sign in test, with a
// token endpoint that answers. Both sign their ID tokens with one test key.
// The code a test sends carries the nonce of the login and the subject the
// token vouches for, as "<nonce>|<subject>", so no state is shared with the
// test.
type signingProviders struct {
	key *ecdsa.PrivateKey
	// clients is the client id each host is configured with.
	clients map[string]string
}

const signingKeyID = "example-key"

func newSigningProviders(t *testing.T) signingProviders {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	return signingProviders{
		key: key,
		clients: map[string]string{
			"keycloak.example.test": "example-keycloak-client",
			"cloud.example.test":    "example-cloud-client",
		},
	}
}

func (s signingProviders) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	issuer := "https://" + r.URL.Host
	rec.Header().Set("Content-Type", "application/json")

	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		_ = json.NewEncoder(rec).Encode(map[string]string{
			"issuer":                 issuer,
			"authorization_endpoint": issuer + "/authorize",
			"token_endpoint":         issuer + "/token",
			"jwks_uri":               issuer + "/certs",
		})
	case "/certs":
		point, err := s.key.PublicKey.Bytes()
		if err != nil {
			return nil, err
		}
		size := (len(point) - 1) / 2
		_ = json.NewEncoder(rec).Encode(map[string]any{"keys": []map[string]string{{
			"kid": signingKeyID, "kty": "EC", "use": "sig", "crv": "P-256",
			"x": base64.RawURLEncoding.EncodeToString(point[1 : 1+size]),
			"y": base64.RawURLEncoding.EncodeToString(point[1+size:]),
		}}})
	case "/token":
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		form, err := url.ParseQuery(string(raw))
		if err != nil {
			return nil, err
		}
		nonce, rest, _ := strings.Cut(form.Get("code"), "|")
		subject, claims, _ := strings.Cut(rest, "|")
		token, err := s.idToken(issuer, s.clients[r.URL.Host], nonce, subject, claims)
		if err != nil {
			return nil, err
		}
		_ = json.NewEncoder(rec).Encode(map[string]string{"id_token": token})
	default:
		rec.WriteHeader(http.StatusNotFound)
	}

	resp := rec.Result()
	resp.Request = r

	return resp, nil
}

// idToken signs an ES256 ID token that passes every check of the provider. The
// claims variant says what it holds about the address, see claimsOf.
func (s signingProviders) idToken(issuer, client, nonce, subject, claims string) (string, error) {
	now := time.Now()
	encode := func(v any) (string, error) {
		raw, err := json.Marshal(v)
		if err != nil {
			return "", err
		}

		return base64.RawURLEncoding.EncodeToString(raw), nil
	}

	header, err := encode(map[string]string{"alg": "ES256", "typ": "JWT", "kid": signingKeyID})
	if err != nil {
		return "", err
	}
	claimSet := map[string]any{
		"iss": issuer, "sub": subject, "aud": client, "azp": client, "nonce": nonce,
		"iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
		"preferred_username": "example-user",
	}
	if claims != claimsNoEmail {
		claimSet["email"] = emailOf(issuer, subject)
	}
	switch claims {
	case claimsUnverified:
		claimSet["email_verified"] = false
	case claimsNoEmail, claimsNoFlag:
	default:
		claimSet["email_verified"] = true
	}
	payload, err := encode(claimSet)
	if err != nil {
		return "", err
	}

	signing := header + "." + payload
	digest := sha256.Sum256([]byte(signing))
	r, sv, err := ecdsa.Sign(rand.Reader, s.key, digest[:])
	if err != nil {
		return "", err
	}
	signature := make([]byte, 64)
	r.FillBytes(signature[:32])
	sv.FillBytes(signature[32:])

	return signing + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// emailOf is the address the test providers vouch for a subject: the subject at
// the host of the issuer, so the same subject at two providers has two
// addresses.
func emailOf(issuer, subject string) string {
	return subject + "@" + strings.TrimPrefix(issuer, "https://")
}

// claimsOf are the variants of the email claims a test provider sends. The
// default is a verified address.
const (
	claimsUnverified = "unverified" // email_verified is false
	claimsNoEmail    = "noemail"    // no email claim at all
	claimsNoFlag     = "noflag"     // an email without email_verified
)

// callbackAt runs a login at the provider called name up to the callback and
// returns the answer of the callback. The provider vouches for subject with the
// claims variant given, "" for a verified address.
func callbackAt(t *testing.T, a *app, name, subject, claims string) *httptest.ResponseRecorder {
	t.Helper()

	start := browserCall(t, a, http.MethodGet, "/login/"+name, "")
	login := loginCookieOf(a, start)
	if start.Code != http.StatusFound || login == nil {
		t.Fatalf("login at %s = %d, want 302 with a login cookie", name, start.Code)
	}
	u, err := url.Parse(start.Header().Get("Location"))
	if err != nil {
		t.Fatalf("location: %v", err)
	}

	code := u.Query().Get("nonce") + "|" + subject + "|" + claims

	return browserCall(t, a, http.MethodGet,
		"/login/"+name+"/callback?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(u.Query().Get("state")), "", login)
}

// signInAt runs a whole sign in at the provider called name, for the account
// the provider calls subject, and returns the session it started.
func signInAt(t *testing.T, a *app, name, subject string) session.Session {
	t.Helper()

	w := callbackAt(t, a, name, subject, "")
	cookie := sessionCookie(a, w)
	if w.Code != http.StatusFound || cookie == nil {
		t.Fatalf("callback at %s = %d %s, want 302 with a session", name, w.Code, w.Body.String())
	}

	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	r.AddCookie(cookie)
	s, ok, err := a.sessions.Read(t.Context(), r)
	if err != nil || !ok {
		t.Fatalf("read session: %v, found %t", err, ok)
	}

	return s
}

// A subject is unique per issuer only. The same subject at the two providers
// is two accounts, and each provider keeps reaching its own.
func TestSignInKeysTheAccountOnIssuerAndSubject(t *testing.T) {
	t.Parallel()
	a, _ := newSetAppOver(t, newSigningProviders(t))

	const shared = "same-subject"

	keycloak := signInAt(t, a, "keycloak", shared)
	cloud := signInAt(t, a, "example-cloud", shared)

	if keycloak.Subject == "" || cloud.Subject == "" {
		t.Fatalf("subjects = %q and %q, want both set", keycloak.Subject, cloud.Subject)
	}
	if keycloak.Subject == cloud.Subject {
		t.Fatalf("the same subject at two issuers reached one account %q", keycloak.Subject)
	}

	if again := signInAt(t, a, "keycloak", shared); again.Subject != keycloak.Subject {
		t.Errorf("a second sign in at keycloak reached %q, want %q", again.Subject, keycloak.Subject)
	}

	// What the first account holds stays out of reach of the second.
	a.notes.add(keycloak.Subject, "private")
	if n := len(a.notes.list(cloud.Subject)); n != 0 {
		t.Errorf("the account at the other provider holds %d notes, want 0", n)
	}
	if n := len(a.notes.list(keycloak.Subject)); n != 1 {
		t.Errorf("the account holds %d notes, want 1", n)
	}
}

// idOfLogin is the id of the account that holds the login, and false for none.
func idOfLogin(t *testing.T, a *app, login string) (string, bool) {
	t.Helper()

	rec, err := a.accountStore.FindByLogin(t.Context(), login)
	if errors.Is(err, account.ErrNotFound) {
		return "", false
	}
	if err != nil {
		t.Fatalf("FindByLogin: %v", err)
	}

	return rec.ID, true
}

// The first sign in creates a local account from the verified address, and the
// next one finds it again, whatever the registration switch says by then.
func TestSignInCreatesTheAccountOnTheFirstSignIn(t *testing.T) {
	t.Parallel()
	a, _ := newSetAppOver(t, newSigningProviders(t))

	const subject = "first-subject"

	first := signInAt(t, a, "keycloak", subject)
	wantLogin := emailOf(keycloakIssuer, subject)

	if first.Subject == "" || first.Username != wantLogin {
		t.Fatalf("session = subject %q, username %q, want an account id and the address %q", first.Subject, first.Username, wantLogin)
	}

	if id, ok := idOfLogin(t, a, wantLogin); !ok || id != first.Subject {
		t.Errorf("the account store holds %q for the login, found %t, want %q", id, ok, first.Subject)
	}

	if linked, _ := a.pageLinks.Linked(t.Context(), first.Subject); !linked {
		t.Error("the new account has no linked identity")
	}

	// Registration closes. The person has an account, so the sign in stays open.
	a.cfg.allowSignup = false

	if again := signInAt(t, a, "keycloak", subject); again.Subject != first.Subject {
		t.Errorf("a second sign in reached %q, want %q", again.Subject, first.Subject)
	}
}

func TestSignInRefusesWhenNoAccountMayBeCreated(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		open   bool
		claims string
		taken  bool
	}{
		{name: "registration closed", open: false},
		{name: "email not verified", open: true, claims: claimsUnverified},
		{name: "email without a verified flag", open: true, claims: claimsNoFlag},
		{name: "no email", open: true, claims: claimsNoEmail},
		{name: "email of an existing account", open: true, taken: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			a, _ := newSetAppEnv(t, newSigningProviders(t), func(env map[string]string) {
				env["ALLOW_SIGNUP"] = strconv.FormatBool(tc.open)
			})

			const subject = "refused-subject"

			var existing string

			if tc.taken {
				rec, err := a.accountStore.Create(t.Context(), account.Record{Login: emailOf(keycloakIssuer, subject)})
				if err != nil {
					t.Fatalf("create the existing account: %v", err)
				}

				existing = rec.ID
			}

			w := callbackAt(t, a, "keycloak", subject, tc.claims)
			if w.Code != http.StatusUnauthorized || sessionCookie(a, w) != nil {
				t.Fatalf("callback = %d with session %t, want 401 and none", w.Code, sessionCookie(a, w) != nil)
			}

			if _, err := a.pageLinks.AccountOf(t.Context(), keycloakIssuer, subject); !errors.Is(err, page.ErrNotFound) {
				t.Errorf("the refused sign in linked the identity: %v", err)
			}

			if tc.taken {
				if linked, _ := a.pageLinks.Linked(t.Context(), existing); linked {
					t.Error("the identity was linked to the account that holds the address")
				}

				return
			}

			if _, ok := idOfLogin(t, a, emailOf(keycloakIssuer, subject)); ok {
				t.Error("the refused sign in created an account")
			}
		})
	}
}

// The address of the provider only differs from the login of an account in the
// case of its letters: it is the same address, so no second account is made and
// the identity is not linked.
func TestSignInRefusesTheAddressOfAnAccountInAnotherCase(t *testing.T) {
	t.Parallel()
	a, _ := newSetAppOver(t, newSigningProviders(t))

	rec, err := a.accountStore.Create(t.Context(), account.Record{Login: emailOf(keycloakIssuer, "Probe-subject")})
	if err != nil {
		t.Fatalf("create the existing account: %v", err)
	}

	const subject = "probe-SUBJECT"

	w := callbackAt(t, a, "keycloak", subject, "")
	if w.Code != http.StatusUnauthorized || sessionCookie(a, w) != nil {
		t.Fatalf("callback = %d with session %t, want 401 and none", w.Code, sessionCookie(a, w) != nil)
	}

	if _, err := a.pageLinks.AccountOf(t.Context(), keycloakIssuer, subject); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("the refused sign in linked the identity: %v", err)
	}

	if linked, _ := a.pageLinks.Linked(t.Context(), rec.ID); linked {
		t.Error("the identity was linked to the account that holds the address")
	}
}

// U+212A KELVIN SIGN is no ASCII k. The account of an address that starts with
// it keeps that address as its login, and the address with the letter k stays a
// different account.
func TestSignInKeepsANonASCIILetterInTheLogin(t *testing.T) {
	t.Parallel()
	a, _ := newSetAppOver(t, newSigningProviders(t))

	const (
		kelvin = "Kprobe"
		ascii  = "kprobe"
	)

	first := signInAt(t, a, "keycloak", kelvin)
	if want := emailOf(keycloakIssuer, kelvin); first.Username != want {
		t.Fatalf("login = %q, want the address as verified, %q", first.Username, want)
	}

	if _, ok := idOfLogin(t, a, emailOf(keycloakIssuer, ascii)); ok {
		t.Fatal("the address with the letter k is held by an account that was made for the Kelvin sign")
	}

	second := signInAt(t, a, "keycloak", ascii)
	if second.Subject == first.Subject {
		t.Errorf("both addresses reached the account %q", first.Subject)
	}
}

// Removing an account removes its links. The same identity then signs in for
// the first time again and gets a new account, instead of a refusal for good.
func TestSignInAfterTheAccountWasRemovedCreatesANewAccount(t *testing.T) {
	t.Parallel()
	a, _ := newSetAppOver(t, newSigningProviders(t))

	const subject = "removed-subject"

	first := signInAt(t, a, "keycloak", subject)

	if err := a.accountStore.remove(t.Context(), first.Subject); err != nil {
		t.Fatalf("remove: %v", err)
	}

	if _, err := a.pageLinks.AccountOf(t.Context(), keycloakIssuer, subject); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("AccountOf after the removal = %v, want ErrNotFound", err)
	}

	if linked, _ := a.pageLinks.Linked(t.Context(), first.Subject); linked {
		t.Error("the removed account still has a linked identity")
	}

	again := signInAt(t, a, "keycloak", subject)
	if again.Subject == "" || again.Subject == first.Subject {
		t.Errorf("sign in after the removal reached %q, want a new account next to %q", again.Subject, first.Subject)
	}
}

func TestLoadConfigReadsSeveralProviders(t *testing.T) {
	t.Parallel()

	env := setEnv(t)
	cfg, err := loadConfig(func(key string) string { return env[key] })
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}

	var names []string
	for _, c := range cfg.oidcConfigs {
		names = append(names, c.Name)
	}
	if got := strings.Join(names, ","); got != "keycloak,example-cloud" {
		t.Errorf("providers = %q, want keycloak,example-cloud in the order of OIDC_PROVIDERS", got)
	}
}

func TestLoadConfigRefusesBadProviders(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		mutate func(env map[string]string)
		want   string
	}{
		{
			name: "no provider at all",
			mutate: func(env map[string]string) {
				delete(env, "OIDC_PROVIDERS")
			},
			want: "OIDC_PROVIDERS",
		},
		{
			name: "a provider without a client id",
			mutate: func(env map[string]string) {
				delete(env, "OIDC_KEYCLOAK_CLIENT_ID")
			},
			want: "OIDC_KEYCLOAK_CLIENT_ID",
		},
		{
			name: "both schemes together",
			mutate: func(env map[string]string) {
				env["OIDC_ISSUER"] = "https://issuer.example.test"
			},
			want: "OIDC_ISSUER",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			env := setEnv(t)
			tc.mutate(env)

			_, err := loadConfig(func(key string) string { return env[key] })
			if err == nil {
				t.Fatal("loadConfig() error = nil")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error does not name %s:\n%v", tc.want, err)
			}
			for _, secret := range []string{"example-keycloak-secret", "example-cloud-secret", keycloakIssuer} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("error holds a value of the environment: %q", secret)
				}
			}
		})
	}
}

func TestSignInRoutesPerProvider(t *testing.T) {
	t.Parallel()
	a, _, _ := newSetApp(t)

	for name, issuer := range map[string]string{"keycloak": keycloakIssuer, "example-cloud": cloudIssuer} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			w := browserCall(t, a, http.MethodGet, "/login/"+name, "")
			if w.Code != http.StatusFound {
				t.Fatalf("login = %d %s, want 302", w.Code, w.Body.String())
			}

			location := w.Header().Get("Location")
			if !strings.HasPrefix(location, issuer+"/authorize?") {
				t.Errorf("location = %q, want the authorize address of %s", location, issuer)
			}

			u, err := url.Parse(location)
			if err != nil {
				t.Fatalf("location: %v", err)
			}
			if got, want := u.Query().Get("redirect_uri"), "https://app.example.test/login/"+name+"/callback"; got != want {
				t.Errorf("redirect_uri = %q, want %q", got, want)
			}
			if loginCookieOf(a, w) == nil {
				t.Error("login set no login cookie")
			}
		})
	}

	t.Run("an unknown provider", func(t *testing.T) {
		t.Parallel()

		if w := browserCall(t, a, http.MethodGet, "/login/nobody", ""); w.Code != http.StatusNotFound {
			t.Errorf("login at an unknown name = %d, want 404", w.Code)
		}
	})

	t.Run("the single provider routes are not mounted", func(t *testing.T) {
		t.Parallel()

		for _, path := range []string{"/login", "/login/callback"} {
			if w := browserCall(t, a, http.MethodGet, path, ""); w.Code != http.StatusNotFound {
				t.Errorf("GET %s = %d, want 404 without a provider called default", path, w.Code)
			}
		}
	})
}

// The login cookie is one for every provider. A callback of another provider
// refuses it before the state is looked at and before any token request.
func TestSignInCallbackRefusesTheLoginOfAnotherProvider(t *testing.T) {
	t.Parallel()
	a, _, tokens := newSetApp(t)

	start := browserCall(t, a, http.MethodGet, "/login/keycloak", "")
	login := loginCookieOf(a, start)
	if login == nil {
		t.Fatalf("login = %d, want a login cookie", start.Code)
	}

	u, err := url.Parse(start.Header().Get("Location"))
	if err != nil {
		t.Fatalf("location: %v", err)
	}
	// The state is the right one: only the provider differs.
	state := u.Query().Get("state")

	w := browserCall(t, a, http.MethodGet, "/login/example-cloud/callback?code=example-code&state="+url.QueryEscape(state), "", login)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("callback of another provider = %d %s, want 401", w.Code, w.Body.String())
	}
	if n := tokens.Load(); n != 0 {
		t.Errorf("token requests = %d, want 0", n)
	}
	for _, c := range w.Result().Cookies() {
		if strings.Contains(c.Name, "session") && c.Value != "" {
			t.Errorf("the refused callback set the cookie %s", c.Name)
		}
	}
}

func TestAccountPageNamesTheProviders(t *testing.T) {
	t.Parallel()
	a, clock, _ := newSetApp(t)

	cookie := enrol(t, a, clock, acctLogin, nil, "")
	if cookie == nil {
		t.Fatal("the account has no session")
	}

	w := browserCall(t, a, http.MethodGet, pageInfo, "", cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("info = %d %s, want 200", w.Code, w.Body.String())
	}

	var got struct {
		OIDC struct {
			Enabled   bool `json:"enabled"`
			Providers []struct {
				Name  string `json:"name"`
				Label string `json:"label"`
			} `json:"providers"`
		} `json:"oidc"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("body %q: %v", w.Body.String(), err)
	}

	if !got.OIDC.Enabled || len(got.OIDC.Providers) != 2 {
		t.Fatalf("oidc = %+v, want enabled with two providers", got.OIDC)
	}
	if p := got.OIDC.Providers[0]; p.Name != "keycloak" || p.Label != "Sign in with Keycloak" {
		t.Errorf("first provider = %+v", p)
	}
	if p := got.OIDC.Providers[1]; p.Name != "example-cloud" || p.Label != "Sign in with Example Cloud" {
		t.Errorf("second provider = %+v", p)
	}
	for _, secret := range []string{"example-keycloak-secret", "example-cloud-secret", "example-cloud-client"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Errorf("info holds %q", secret)
		}
	}
}

func TestAccountPageLinkPerProvider(t *testing.T) {
	t.Parallel()
	a, clock, tokens := newSetApp(t)

	cookie := enrol(t, a, clock, acctLogin, nil, "")
	if cookie == nil {
		t.Fatal("the account has no session")
	}

	start := func(provider string) *httptest.ResponseRecorder {
		return a.serve(t, accountCall{
			method: http.MethodPost, path: pageOIDCLink, body: map[string]string{"provider": provider},
			cookie: cookie, token: tokenOf(t, a, cookie),
		})
	}

	t.Run("each provider gets its own address", func(t *testing.T) {
		t.Parallel()

		for name, issuer := range map[string]string{"keycloak": keycloakIssuer, "example-cloud": cloudIssuer} {
			w := start(name)
			if w.Code != http.StatusOK {
				t.Fatalf("start %s = %d %s, want 200", name, w.Code, w.Body.String())
			}

			var got struct {
				Redirect string `json:"redirect"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatalf("body %q: %v", w.Body.String(), err)
			}
			if !strings.HasPrefix(got.Redirect, issuer+"/authorize?") {
				t.Errorf("start %s redirect = %q, want the address of %s", name, got.Redirect, issuer)
			}
		}
	})

	t.Run("a name is required with several providers", func(t *testing.T) {
		t.Parallel()

		if w := start(""); w.Code != http.StatusBadRequest {
			t.Errorf("start without a name = %d, want 400", w.Code)
		}
	})

	t.Run("an unknown name", func(t *testing.T) {
		t.Parallel()

		w := start("nobody")
		if w.Code != http.StatusBadRequest {
			t.Errorf("start at an unknown name = %d, want 400", w.Code)
		}
		if loginCookieOf(a, w) != nil {
			t.Error("a refused start set a login cookie")
		}
	})

	// A link started at one provider must not finish at the callback of the
	// other, whatever the state says. The refusal is the landing page with
	// link=failed, and no token is requested.
	t.Run("the callback of another provider", func(t *testing.T) {
		// Not parallel: the token counter is shared with the next case.

		w := start("keycloak")
		login := loginCookieOf(a, w)
		if login == nil {
			t.Fatalf("start = %d %s, want a login cookie", w.Code, w.Body.String())
		}

		var got struct {
			Redirect string `json:"redirect"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("body: %v", err)
		}
		u, err := url.Parse(got.Redirect)
		if err != nil {
			t.Fatalf("redirect: %v", err)
		}

		before := tokens.Load()
		cb := browserCall(t, a, http.MethodGet,
			"/login/example-cloud/callback?code=example-code&state="+url.QueryEscape(u.Query().Get("state")), "", cookie, login)
		if cb.Code != http.StatusSeeOther || cb.Header().Get("Location") != "/account?link=failed" {
			t.Errorf("callback = %d to %q, want 303 to /account?link=failed", cb.Code, cb.Header().Get("Location"))
		}
		if n := tokens.Load() - before; n != 0 {
			t.Errorf("token requests = %d, want 0", n)
		}
	})

	t.Run("the callback of its own provider reaches the exchange", func(t *testing.T) {
		// Not parallel: it reads the token counter.

		w := start("keycloak")
		login := loginCookieOf(a, w)
		if login == nil {
			t.Fatalf("start = %d %s, want a login cookie", w.Code, w.Body.String())
		}

		var got struct {
			Redirect string `json:"redirect"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("body: %v", err)
		}
		u, err := url.Parse(got.Redirect)
		if err != nil {
			t.Fatalf("redirect: %v", err)
		}

		before := tokens.Load()
		cb := browserCall(t, a, http.MethodGet,
			"/login/keycloak/callback?code=example-code&state="+url.QueryEscape(u.Query().Get("state")), "", cookie, login)
		// The fake provider refuses the code, so the link ends in failed. The
		// token request proves the callback of the right provider went on.
		if cb.Header().Get("Location") != "/account?link=failed" {
			t.Errorf("callback location = %q, want /account?link=failed", cb.Header().Get("Location"))
		}
		if n := tokens.Load() - before; n != 1 {
			t.Errorf("token requests = %d, want 1", n)
		}
	})
}

// A site with the single provider variables keeps its routes and gets the
// named ones for the provider called default.
func TestSingleProviderKeepsItsRoutes(t *testing.T) {
	t.Parallel()
	a, _ := newAccountApp(t, false, 100)

	for _, path := range []string{"/login", "/login/default"} {
		w := browserCall(t, a, http.MethodGet, path, "")
		if w.Code != http.StatusFound {
			t.Errorf("GET %s = %d, want 302", path, w.Code)
		}
		if !strings.HasPrefix(w.Header().Get("Location"), linkIssuer+"/authorize?") {
			t.Errorf("GET %s location = %q", path, w.Header().Get("Location"))
		}
	}

	// The legacy callback and the named one are the same handler.
	login := loginCookieOf(a, browserCall(t, a, http.MethodGet, "/login", ""))
	if login == nil {
		t.Fatal("login set no login cookie")
	}
	if w := browserCall(t, a, http.MethodGet, "/login/default/callback?error=access_denied", "", login); w.Code != http.StatusUnauthorized {
		t.Errorf("named callback of the default provider = %d, want 401", w.Code)
	}
}
