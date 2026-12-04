// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/logging"
	"github.com/ostendorf-cloud/govue/oidc"
)

// Fake values only. The marker texts stand for a value that must never reach a
// response or a log line.
const (
	idpIssuer    = "https://issuer.example.test"
	idpClientID  = "fake-client"
	linkSubject  = "marker-subject-7c1e"
	otherSubject = "marker-subject-other"
	accountA     = "account-a"
	accountB     = "account-b"
	loginCookie  = "fake-login"
)

// idpNow is the clock of the provider and of its tokens.
var idpNow = time.Date(2026, 11, 12, 9, 0, 0, 0, time.UTC)

// idpKey is generated once per run, since a 2048 bit RSA key costs real time.
var idpKey = sync.OnceValue(func() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}

	return key
})

// linkIDP is a fake identity provider answered in process: no socket, no
// network. It serves the discovery document, the key set and the token
// endpoint.
type linkIDP struct {
	t *testing.T

	// issuer is the issuer this provider answers for. Empty: idpIssuer.
	issuer string

	// Knobs the tests turn.
	down        bool
	tokenStatus int
	idToken     string

	mu         sync.Mutex
	tokenCalls int
}

func (p *linkIDP) issuerURL() string {
	if p.issuer == "" {
		return idpIssuer
	}

	return p.issuer
}

func (p *linkIDP) RoundTrip(r *http.Request) (*http.Response, error) {
	if p.down {
		return nil, errors.New("fake dial failure: marker-cause-text")
	}

	rec := httptest.NewRecorder()

	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		p.writeJSON(rec, map[string]string{
			"issuer":                 p.issuerURL(),
			"authorization_endpoint": p.issuerURL() + "/authorize",
			"token_endpoint":         p.issuerURL() + "/token",
			"jwks_uri":               p.issuerURL() + "/certs",
		})
	case "/certs":
		key := idpKey().PublicKey
		p.writeJSON(rec, map[string]any{"keys": []map[string]string{{
			"kid": "key-1", "kty": "RSA", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	case "/token":
		p.mu.Lock()
		p.tokenCalls++
		p.mu.Unlock()

		status := p.tokenStatus
		if status == 0 {
			status = http.StatusOK
		}

		rec.Header().Set("Content-Type", "application/json")
		rec.WriteHeader(status)
		_, _ = rec.WriteString(`{"id_token":"` + p.idToken + `"}`)
	default:
		rec.WriteHeader(http.StatusNotFound)
	}

	resp := rec.Result()
	resp.Request = r

	return resp, nil
}

func (p *linkIDP) writeJSON(w http.ResponseWriter, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		p.t.Errorf("marshal the provider answer: %v", err)

		return
	}

	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

// issue makes the token endpoint answer an ID token for subject and nonce.
func (p *linkIDP) issue(subject, nonce string) {
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": "key-1"})
	payload, _ := json.Marshal(map[string]any{
		"iss": p.issuerURL(), "sub": subject, "aud": idpClientID, "azp": idpClientID,
		"exp": idpNow.Add(5 * time.Minute).Unix(), "iat": idpNow.Unix(), "nonce": nonce,
		"preferred_username": "simon", "email": "simon@example.test",
	})

	signing := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(signing))

	signature, err := rsa.SignPKCS1v15(rand.Reader, idpKey(), crypto.SHA256, digest[:])
	if err != nil {
		p.t.Fatalf("sign the ID token: %v", err)
	}

	p.idToken = signing + "." + base64.RawURLEncoding.EncodeToString(signature)
}

// memLinks is an [OIDCLinks] with the semantics of the contract: an identity is
// held by one account, linking it again to the same account reports true.
type memLinks struct {
	mu    sync.Mutex
	owner map[string]string
	calls []linkCall

	// handles gives every held identity its handle, see [OIDCIdentity.ID].
	handles map[string]string
	issued  int
	// passwordless is the set of accounts without a password hash, which the
	// atomic step of Unlink reads under the lock of the links.
	passwordless map[string]bool
	unlinks      []string

	linkErr   error
	linkedErr error
	listErr   error
	unlinkErr error
}

type linkCall struct{ id, issuer, subject string }

func newMemLinks() *memLinks {
	return &memLinks{owner: map[string]string{}, handles: map[string]string{}, passwordless: map[string]bool{}}
}

func identityKey(issuer, subject string) string { return issuer + "\x00" + subject }

// hold makes accountID the owner of an identity before the test starts.
func (m *memLinks) hold(issuer, subject, accountID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.take(identityKey(issuer, subject), accountID)
}

// take makes accountID the owner of key and gives a new key a handle. The
// caller holds the lock.
func (m *memLinks) take(key, accountID string) {
	m.owner[key] = accountID

	if _, ok := m.handles[key]; !ok {
		m.issued++
		m.handles[key] = fmt.Sprintf("link-%d", m.issued)
	}
}

func (m *memLinks) Linked(_ context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.linkedErr != nil {
		return false, m.linkedErr
	}

	for _, owner := range m.owner {
		if owner == id {
			return true, nil
		}
	}

	return false, nil
}

func (m *memLinks) Link(_ context.Context, id, issuer, subject string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.calls = append(m.calls, linkCall{id: id, issuer: issuer, subject: subject})

	if m.linkErr != nil {
		return false, m.linkErr
	}

	key := identityKey(issuer, subject)
	if owner, held := m.owner[key]; held && owner != id {
		return false, nil
	}

	m.take(key, id)

	return true, nil
}

func (m *memLinks) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()

	return len(m.calls)
}

// ownerOf is the account that holds the identity of linkSubject at issuer.
func (m *memLinks) ownerOf(issuer string) string {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.owner[identityKey(issuer, linkSubject)]
}

// cookieLogins is an [oidc.LoginStore] that keeps the login as plain JSON in a
// cookie. It does not sign: a test that needs a forged value writes one by
// hand. Like the real codec it clears the cookie on every read.
type cookieLogins struct {
	// last is the JSON of the login the page stored last.
	last []byte
}

func (c *cookieLogins) SetLoginCookie(w http.ResponseWriter, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}

	c.last = raw
	http.SetCookie(w, &http.Cookie{Name: loginCookie, Value: base64.RawURLEncoding.EncodeToString(raw), Path: "/"})

	return nil
}

func (c *cookieLogins) ReadLoginCookie(w http.ResponseWriter, r *http.Request, into any) error {
	c.ClearLoginCookie(w)

	cookie, err := r.Cookie(loginCookie)
	if err != nil {
		return errors.New("no login cookie")
	}

	raw, err := base64.RawURLEncoding.DecodeString(cookie.Value)
	if err != nil {
		return errors.New("login cookie does not decode")
	}

	return json.Unmarshal(raw, into)
}

func (c *cookieLogins) ClearLoginCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: loginCookie, MaxAge: -1, Path: "/"})
}

// forgedCookie is a login cookie with a value the page never wrote.
func forgedCookie(fields map[string]any) *http.Cookie {
	raw, _ := json.Marshal(fields)

	return &http.Cookie{Name: loginCookie, Value: base64.RawURLEncoding.EncodeToString(raw)}
}

// linkFixture is the page with the OIDC link on, against the fake provider.
type linkFixture struct {
	t        *testing.T
	h        *Handlers
	idp      *linkIDP
	links    *memLinks
	logins   *cookieLogins
	provider *oidc.Provider
	logs     *bytes.Buffer

	// who is the session every request carries.
	who session
}

func newLinkFixture(t *testing.T, adjust ...func(*Config)) *linkFixture {
	t.Helper()

	f := &linkFixture{
		t:      t,
		idp:    &linkIDP{t: t},
		links:  newMemLinks(),
		logins: &cookieLogins{},
		logs:   &bytes.Buffer{},
		who:    session{id: account.Identity{ID: accountA, Login: fixLogin}, ok: true},
	}

	provider, err := oidc.New(oidc.Config{
		Issuer:       idpIssuer,
		ClientID:     idpClientID,
		ClientSecret: "fake-client-secret",
		RedirectURL:  "https://app.example.test/login/callback",
		HTTPClient:   &http.Client{Transport: f.idp},
		Now:          func() time.Time { return idpNow },
	})
	if err != nil {
		t.Fatalf("oidc.New: %v", err)
	}

	f.provider = provider

	cfg := baseConfig(t, session{})
	cfg.CurrentIdentity = func(r *http.Request) (account.Identity, bool, error) { return f.who.current(r) }
	cfg.Logger = slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	cfg.OIDC = &OIDCConfig{Provider: provider, Logins: f.logins, Links: f.links}

	for _, fn := range adjust {
		fn(&cfg)
	}

	h, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	f.h = h

	return f
}

// do serves one request to h with a logger the test can read.
func (f *linkFixture) do(h http.Handler, method, target string, body io.Reader, mods ...func(*http.Request)) *httptest.ResponseRecorder {
	ctx := logging.NewContext(context.Background(), logging.New(f.logs, slog.LevelDebug))
	r := httptest.NewRequestWithContext(ctx, method, target, body)

	for _, mod := range mods {
		mod(r)
	}

	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	return w
}

// asJSON marks the request as a JSON request.
func asJSON(r *http.Request) { r.Header.Set("Content-Type", "application/json") }

// startLink posts the empty body the Vue client sends and returns the answer.
func (f *linkFixture) startLink(mods ...func(*http.Request)) *httptest.ResponseRecorder {
	f.t.Helper()

	mods = append([]func(*http.Request){asJSON}, mods...)

	return f.do(f.h.OIDCLink(), http.MethodPost, "/oidc/link", strings.NewReader("{}"), mods...)
}

// begin runs a link start as the current session and returns the login cookie
// of the answer together with the login in it.
func (f *linkFixture) begin() (*http.Cookie, oidc.Login) {
	f.t.Helper()

	rec := f.startLink()
	if rec.Code != http.StatusOK {
		f.t.Fatalf("start = %d %s, want 200", rec.Code, rec.Body.String())
	}

	cookie := sentLoginCookie(rec)
	if cookie == nil || cookie.MaxAge < 0 {
		f.t.Fatal("the start set no login cookie")
	}

	return cookie, f.decodeLogin(cookie)
}

func (f *linkFixture) decodeLogin(c *http.Cookie) oidc.Login {
	f.t.Helper()

	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil {
		f.t.Fatalf("login cookie: %v", err)
	}

	var login oidc.Login
	if err := json.Unmarshal(raw, &login); err != nil {
		f.t.Fatalf("login cookie: %v", err)
	}

	return login
}

// finish serves the callback of the link handlers for a provider that answers
// with an ID token for subject.
func (f *linkFixture) finish(cookie *http.Cookie, login oidc.Login, subject string) *httptest.ResponseRecorder {
	f.t.Helper()

	f.idp.issue(subject, login.Nonce)

	target := "/login/callback?" + url.Values{"state": {login.State}, "code": {"fake-code"}}.Encode()

	return f.do(f.h.OIDCLinkHandlers().Callback(), http.MethodGet, target, nil, func(r *http.Request) { r.AddCookie(cookie) })
}

// sentLoginCookie returns the last login cookie the response set.
func sentLoginCookie(w *httptest.ResponseRecorder) *http.Cookie {
	var found *http.Cookie

	for _, c := range w.Result().Cookies() {
		if c.Name == loginCookie {
			found = c
		}
	}

	return found
}
