// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package pagetest_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/accounttest"
	"github.com/ostendorf-cloud/govue/account/page"
	"github.com/ostendorf-cloud/govue/account/page/pagetest"
	"github.com/ostendorf-cloud/govue/mail"
)

const (
	password   = "fake-correct-password-1"
	revokePage = "https://app.example.test/account/revoke"
)

var passwordHash = sync.OnceValues(func() (string, error) {
	hasher, err := account.NewHasher(account.HasherConfig{})
	if err != nil {
		return "", err
	}

	return hasher.HashPassword(context.Background(), password)
})

// memorySite is a site over memory: accounts, sessions and the deletion queue.
// Each lookup refuses a queued account, as the contract asks.
type memorySite struct {
	deletions *page.MemoryDeletions
	accounts  *accounttest.MemoryStore
	svc       *account.Service

	mu       sync.Mutex
	logins   map[string]string
	sessions map[string]string
}

// guarded is the account store of the password sign in path.
type guarded struct {
	*accounttest.MemoryStore

	site *memorySite
}

func (g guarded) FindByLogin(ctx context.Context, login string) (account.Record, error) {
	rec, err := g.MemoryStore.FindByLogin(ctx, login)
	if err != nil {
		return account.Record{}, err
	}

	if g.site.deletions.Queued(rec.ID) {
		return account.Record{}, account.ErrNotFound
	}

	return rec, nil
}

// pageStore is the [page.Store] of the site.
type pageStore struct {
	*page.MemoryDeletions

	site *memorySite
}

func (s pageStore) LoginTaken(_ context.Context, login string) (bool, error) {
	s.site.mu.Lock()
	defer s.site.mu.Unlock()

	for _, l := range s.site.logins {
		if l == login {
			return true, nil
		}
	}

	return false, nil
}

func (s pageStore) SetLogin(_ context.Context, id, oldLogin, newLogin string) error {
	s.site.mu.Lock()
	defer s.site.mu.Unlock()

	if s.site.deletions.Queued(id) || s.site.logins[id] != oldLogin {
		return page.ErrConflict
	}

	for other, l := range s.site.logins {
		if other != id && l == newLogin {
			return page.ErrConflict
		}
	}

	s.site.logins[id] = newLogin

	return nil
}

func newMemorySite(t *testing.T) pagetest.Site {
	t.Helper()

	site := &memorySite{
		deletions: page.NewMemoryDeletions(nil),
		accounts:  accounttest.NewMemoryStore(accounttest.MemoryConfig{}),
		logins:    map[string]string{},
		sessions:  map[string]string{},
	}

	hasher, err := account.NewHasher(account.HasherConfig{})
	if err != nil {
		t.Fatalf("NewHasher: %v", err)
	}

	site.svc, err = account.NewService(account.ServiceConfig{
		Store:  guarded{MemoryStore: site.accounts, site: site},
		Hasher: hasher,
		Issuer: "Example",
		EndSessions: func(_ context.Context, id string) error {
			site.mu.Lock()
			defer site.mu.Unlock()

			for token, owner := range site.sessions {
				if owner == id {
					delete(site.sessions, token)
				}
			}

			return nil
		},
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	// The password path signs in through the guarded store, the passkey path
	// through a lookup by id.
	guard := guarded{MemoryStore: site.accounts, site: site}

	return pagetest.Site{
		Config: page.Config{
			Accounts: site.svc,
			Store:    pageStore{MemoryDeletions: site.deletions, site: site},
			CurrentIdentity: func(r *http.Request) (account.Identity, bool, error) {
				cookie, err := r.Cookie("sid")
				if err != nil {
					return account.Identity{}, false, nil
				}

				site.mu.Lock()
				defer site.mu.Unlock()

				id, ok := site.sessions[cookie.Value]
				if !ok || site.deletions.Queued(id) {
					return account.Identity{}, false, nil
				}

				return account.Identity{ID: id, Login: site.logins[id]}, true, nil
			},
			DeleteData: func(context.Context, string) error { return nil },
			RevokeURL:  revokePage,
			Texts: page.Texts{
				Deletion: func(_, link string, due time.Time) mail.Message {
					return mail.Message{Subject: "deletion", Body: link + "\n" + due.UTC().Format(time.RFC3339)}
				},
			},
		},
		NewAccount: func(t *testing.T) pagetest.Account {
			t.Helper()

			hash, err := passwordHash()
			if err != nil {
				t.Fatalf("hash: %v", err)
			}

			var raw [8]byte
			if _, err := rand.Read(raw[:]); err != nil {
				t.Fatalf("rand: %v", err)
			}

			login := "person-" + hex.EncodeToString(raw[:]) + "@example.test"

			rec, err := site.accounts.Create(t.Context(), account.Record{Login: login, PasswordHash: hash})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}

			site.mu.Lock()
			site.logins[rec.ID] = login
			site.mu.Unlock()

			return pagetest.Account{Identity: account.Identity{ID: rec.ID, Login: login}, Password: password}
		},
		SessionRequest: func(t *testing.T, id account.Identity) *http.Request {
			t.Helper()

			var raw [16]byte
			if _, err := rand.Read(raw[:]); err != nil {
				t.Fatalf("rand: %v", err)
			}

			token := hex.EncodeToString(raw[:])

			site.mu.Lock()
			site.sessions[token] = id.ID
			site.mu.Unlock()

			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			r.AddCookie(&http.Cookie{Name: "sid", Value: token})

			return r
		},
		SignIn: []pagetest.SignInPath{
			{
				Name: "password",
				Allows: func(t *testing.T, id account.Identity) bool {
					t.Helper()

					_, err := guard.FindByLogin(t.Context(), id.Login)

					return err == nil
				},
			},
			{
				Name: "passkey",
				Allows: func(_ *testing.T, id account.Identity) bool {
					return !site.deletions.Queued(id.ID)
				},
			},
		},
	}
}

func TestRun_memorySite(t *testing.T) {
	t.Parallel()

	pagetest.Run(t, pagetest.Harness{NewSite: newMemorySite})
}

// A config without DeleteData skips the deletion checks and keeps the store
// checks.
func TestRun_memorySiteWithoutDeletion(t *testing.T) {
	t.Parallel()

	pagetest.Run(t, pagetest.Harness{
		NewSite: func(t *testing.T) pagetest.Site {
			s := newMemorySite(t)
			s.Config.DeleteData = nil
			s.Config.RevokeURL = ""
			s.Config.Texts = page.Texts{}

			return s
		},
	})
}
