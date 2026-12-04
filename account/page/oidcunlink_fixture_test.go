// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/oidc"
)

// unlinkIssuer is the one issuer of the unlink tests that use a single
// provider.
const unlinkIssuer = "https://issuer.example.test"

// Identities returns the identities the account holds, in the order of their
// handles, so a test can read the list.
func (m *memLinks) Identities(_ context.Context, accountID string) ([]OIDCIdentity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.listErr != nil {
		return nil, m.listErr
	}

	out := []OIDCIdentity{}

	for key, owner := range m.owner {
		if owner != accountID {
			continue
		}

		issuer, _, _ := cutIdentityKey(key)
		out = append(out, OIDCIdentity{ID: m.handles[key], Issuer: issuer})
	}

	slices.SortFunc(out, func(a, b OIDCIdentity) int {
		switch {
		case a.ID < b.ID:
			return -1
		case a.ID > b.ID:
			return 1
		default:
			return 0
		}
	})

	return out, nil
}

// Unlink is the atomic step of the contract: the check of the last method and
// the removal run under one lock.
func (m *memLinks) Unlink(_ context.Context, accountID, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.unlinks = append(m.unlinks, id)

	if m.unlinkErr != nil {
		return m.unlinkErr
	}

	var (
		target string
		held   int
	)

	for key, owner := range m.owner {
		if owner != accountID {
			continue
		}

		held++

		if m.handles[key] == id {
			target = key
		}
	}

	if target == "" {
		return ErrNotFound
	}

	if m.passwordless[accountID] && held == 1 {
		return ErrLastMethod
	}

	delete(m.owner, target)
	delete(m.handles, target)

	return nil
}

// unlinkCalls returns the handles Unlink was called with.
func (m *memLinks) unlinkCalls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()

	return slices.Clone(m.unlinks)
}

// handleOf returns the handle of the identity of subject at the issuer of the
// unlink tests.
func (m *memLinks) handleOf(subject string) string {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.handles[identityKey(unlinkIssuer, subject)]
}

// holds reports whether accountID holds the identity of subject at the issuer
// of the unlink tests.
func (m *memLinks) holds(accountID, subject string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	owner, ok := m.owner[identityKey(unlinkIssuer, subject)]

	return ok && owner == accountID
}

func cutIdentityKey(key string) (issuer, subject string, ok bool) {
	for i := 0; i < len(key); i++ {
		if key[i] == 0 {
			return key[:i], key[i+1:], true
		}
	}

	return key, "", false
}

// oidcChangeCall is one call of [OIDCConfig.Changed].
type oidcChangeCall struct {
	accountID string
	change    OIDCChange
}

// oidcChangeLog is an [OIDCConfig.Changed] that records its calls and can fail
// or panic on demand.
type oidcChangeLog struct {
	mu        sync.Mutex
	calls     []oidcChangeCall
	err       error
	panicWith any
}

func (c *oidcChangeLog) changed(_ context.Context, accountID string, change OIDCChange) error {
	c.mu.Lock()
	c.calls = append(c.calls, oidcChangeCall{accountID: accountID, change: change})
	err, p := c.err, c.panicWith
	c.mu.Unlock()

	if p != nil {
		panic(p)
	}

	return err
}

func (c *oidcChangeLog) got() []oidcChangeCall {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.calls)
}

// unlinkFixture is the unlink over a real account service. The account of id
// has a password, the account of bare has none. Both hold links in links.
type unlinkFixture struct {
	t *testing.T

	h       *Handlers
	links   *memLinks
	changes *oidcChangeLog
	logs    *syncBuffer

	id   account.Identity
	bare account.Identity

	// who is the session of every request.
	who *session
}

func newUnlinkFixture(t *testing.T, adjust ...func(*Config)) *unlinkFixture {
	t.Helper()

	hash, err := passwordHash()
	if err != nil {
		t.Fatalf("hash the fixture password: %v", err)
	}

	svc, store := newAccounts(t)

	fx := &unlinkFixture{
		t:       t,
		links:   newMemLinks(),
		changes: &oidcChangeLog{},
		logs:    &syncBuffer{},
	}

	fx.id = seedAccount(t, store, hash)

	rec, err := store.Create(t.Context(), account.Record{Login: "bare@example.com"})
	if err != nil {
		t.Fatalf("Create the account without a password: %v", err)
	}

	fx.bare = account.Identity{ID: rec.ID, Login: rec.Login}
	fx.links.passwordless[fx.bare.ID] = true
	fx.who = &session{id: fx.id, ok: true}

	cfg := Config{
		Accounts:        svc,
		Store:           fakeStore{},
		CurrentIdentity: func(r *http.Request) (account.Identity, bool, error) { return fx.who.current(r) },
		Logger:          slog.New(slog.NewTextHandler(fx.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		OIDC: &OIDCConfig{
			Provider:   newProvider(t),
			Logins:     fakeLogins{},
			Links:      fx.links,
			Identities: fx.links,
			Changed:    fx.changes.changed,
		},
	}
	wide(&cfg)

	for _, fn := range adjust {
		fn(&cfg)
	}

	fx.h, err = New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	return fx
}

// unlink posts an unlink request.
func (fx *unlinkFixture) unlink(handle, password string, edit ...func(*http.Request)) *httptest.ResponseRecorder {
	fx.t.Helper()

	return post(fx.h.OIDCUnlink(), map[string]string{"id": handle, "current_password": password}, edit...)
}

// newOIDCSet builds a set with one provider per name, each at the issuer the
// map names.
func newOIDCSet(t *testing.T, issuers map[string]string, order ...string) *oidc.Set {
	t.Helper()

	var configs []oidc.ProviderConfig

	for _, name := range order {
		configs = append(configs, oidc.ProviderConfig{
			Name:  name,
			Label: "Sign in with " + name,
			Config: oidc.Config{
				Issuer:       issuers[name],
				ClientID:     idpClientID,
				ClientSecret: "fake-client-secret",
				RedirectURL:  "https://app.example.test" + oidc.CallbackPath(name),
			},
		})
	}

	set, err := oidc.NewSet(configs...)
	if err != nil {
		t.Fatalf("oidc.NewSet: %v", err)
	}

	return set
}
