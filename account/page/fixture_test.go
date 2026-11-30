// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/accounttest"
	"github.com/ostendorf-cloud/govue/mail"
	"github.com/ostendorf-cloud/govue/oidc"
)

// Fake values only. None of them is anybody's account, login or address.
const (
	fixLogin = "alice@example.com"
	fixFrom  = "noreply@example.test"
)

// errFake is what a fake store answers when a test makes it fail. Its text
// stands for a cause that must never reach a client.
var errFake = errors.New("fake store failure: marker-cause-text")

// fakeStore is a [Store] that does nothing. The handlers of this block call
// none of its methods.
type fakeStore struct{}

func (fakeStore) LoginTaken(context.Context, string) (bool, error) { return false, nil }

func (fakeStore) SetLogin(context.Context, string, string, string) error { return nil }

func (fakeStore) QueueDeletion(_ context.Context, _ string, _ TokenHash, due time.Time) (bool, time.Time, error) {
	return true, due, nil
}

func (fakeStore) ClearDeletion(context.Context, TokenHash, time.Time) (string, error) {
	return "", ErrNotFound
}

func (fakeStore) ClaimDeletions(context.Context, time.Time, int, time.Duration) ([]string, error) {
	return nil, nil
}

func (fakeStore) DeleteAccount(context.Context, string, time.Time) error { return nil }

// fakeSender is a [mail.Sender] that sends nothing.
type fakeSender struct{}

func (fakeSender) Send(context.Context, mail.Message) error { return nil }

// fakeLinks is an [OIDCLinks] with a canned answer.
type fakeLinks struct {
	linked bool
	err    error
}

func (f fakeLinks) Linked(context.Context, string) (bool, error) { return f.linked, f.err }

func (fakeLinks) Link(context.Context, string, string, string) (bool, error) { return true, nil }

// fakeLogins is an [oidc.LoginStore] that keeps nothing.
type fakeLogins struct{}

func (fakeLogins) SetLoginCookie(http.ResponseWriter, any) error { return nil }

func (fakeLogins) ReadLoginCookie(http.ResponseWriter, *http.Request, any) error {
	return errors.New("no cookie")
}

func (fakeLogins) ClearLoginCookie(http.ResponseWriter) {}

// failingStore makes the account lookup fail on demand.
type failingStore struct {
	*accounttest.MemoryStore

	mu   sync.Mutex
	fail error
}

func (s *failingStore) FindByLogin(ctx context.Context, login string) (account.Record, error) {
	s.mu.Lock()
	fail := s.fail
	s.mu.Unlock()

	if fail != nil {
		return account.Record{}, fail
	}

	return s.MemoryStore.FindByLogin(ctx, login)
}

func (s *failingStore) failWith(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fail = err
}

// newAccounts returns a service over an in memory store with the real
// hasher. A test that derives a password pays one Argon2id run for it.
func newAccounts(t *testing.T) (*account.Service, *failingStore) {
	t.Helper()

	return newAccountsEnding(t, func(context.Context, string) error { return nil })
}

// newAccountsEnding is newAccounts with the callback that ends the sessions of
// an account.
func newAccountsEnding(t *testing.T, end func(ctx context.Context, id string) error) (*account.Service, *failingStore) {
	t.Helper()

	hasher, err := account.NewHasher(account.HasherConfig{})
	if err != nil {
		t.Fatalf("NewHasher: %v", err)
	}

	store := &failingStore{MemoryStore: accounttest.NewMemoryStore(accounttest.MemoryConfig{})}
	svc, err := account.NewService(account.ServiceConfig{
		Store:       store,
		Hasher:      hasher,
		Issuer:      "Example",
		EndSessions: end,
		Logger:      slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	return svc, store
}

// newProvider returns an OIDC provider that has not talked to anyone: New
// does no discovery.
func newProvider(t *testing.T) *oidc.Provider {
	t.Helper()

	p, err := oidc.New(oidc.Config{
		Issuer:       "https://issuer.example.test",
		ClientID:     "fake-client",
		ClientSecret: "fake-client-secret",
		RedirectURL:  "https://app.example.test/callback",
	})
	if err != nil {
		t.Fatalf("oidc.New: %v", err)
	}

	return p
}

// session is the identity a fake session middleware hands the handlers.
type session struct {
	id  account.Identity
	ok  bool
	err error
}

func (s session) current(*http.Request) (account.Identity, bool, error) { return s.id, s.ok, s.err }

// baseConfig is the least a [Config] needs, with every control off.
func baseConfig(t *testing.T, s session) Config {
	t.Helper()

	svc, _ := newAccounts(t)

	return Config{Accounts: svc, Store: fakeStore{}, CurrentIdentity: s.current}
}

// The four controls, each as the fields it needs and nothing else.

func withPassword(*testing.T) func(*Config) {
	return func(c *Config) { c.Password = true }
}

func withMailChange(*testing.T) func(*Config) {
	return func(c *Config) {
		c.Sender = fakeSender{}
		c.From = fixFrom
		c.Pending = NewMemoryStore(0)
		c.ConfirmURL = "https://app.example.test/account/confirm"
		c.Texts.Confirm = func(string, string) mail.Message { return mail.Message{} }
		c.Texts.Taken = func(string) mail.Message { return mail.Message{} }
		c.Texts.Notice = func(string, string, time.Time) mail.Message { return mail.Message{} }
	}
}

func withDeletion(*testing.T) func(*Config) {
	return func(c *Config) {
		c.Sender = fakeSender{}
		c.From = fixFrom
		c.DeleteData = func(context.Context, string) error { return nil }
		c.RevokeURL = "https://app.example.test/account/revoke"
		c.Texts.Deletion = func(string, string, time.Time) mail.Message { return mail.Message{} }
	}
}

func withOIDC(t *testing.T) func(*Config) {
	return func(c *Config) {
		c.OIDC = &OIDCConfig{Provider: newProvider(t), Logins: fakeLogins{}, Links: fakeLinks{}}
	}
}

// get serves one GET to h with no Origin header, as a same origin fetch.
func get(h http.Handler) *httptest.ResponseRecorder {
	return serve(h, http.MethodGet)
}

func serve(h http.Handler, method string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), method, "/info", nil))

	return w
}
