// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/oidc"
)

const (
	regIssuer  = "https://idp.example.test"
	regSubject = "subject-1"
	regEmail   = "new@example.test"
)

// fakeAccounts is an OIDCAccounts with the uniqueness of a SQL adapter: one
// account per login and one account per identity, both decided under one lock
// inside Register, the way a transaction with two unique keys decides them.
type fakeAccounts struct {
	mu       sync.Mutex
	next     int
	logins   map[string]string // folded login to account id
	byID     map[string]string // account id to login
	links    map[[2]string]string
	records  []account.Record
	registry int // Register calls

	// beforeRegister runs inside Register before the checks, with the lock
	// held, to let another sign in win the race.
	beforeRegister func(f *fakeAccounts)

	lookupErr   error
	registerErr error
}

func newFakeAccounts() *fakeAccounts {
	return &fakeAccounts{
		logins: map[string]string{},
		byID:   map[string]string{},
		links:  map[[2]string]string{},
	}
}

// add stores an account the way a local signup does, without a link.
func (f *fakeAccounts) add(login string) string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.addLocked(login)
}

func (f *fakeAccounts) addLocked(login string) string {
	f.next++
	id := "acct-" + strconv.Itoa(f.next)
	f.logins[account.FoldLogin(login)] = id
	f.byID[id] = login

	return id
}

func (f *fakeAccounts) linkLocked(id, issuer, subject string) {
	f.links[[2]string{issuer, subject}] = id
}

func (f *fakeAccounts) AccountOf(_ context.Context, issuer, subject string) (account.Identity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.lookupErr != nil {
		return account.Identity{}, f.lookupErr
	}

	id, ok := f.links[[2]string{issuer, subject}]
	if !ok {
		return account.Identity{}, ErrNotFound
	}

	return account.Identity{ID: id, Login: f.byID[id]}, nil
}

func (f *fakeAccounts) Register(_ context.Context, rec account.Record, issuer, subject string) (account.Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.registry++
	if f.beforeRegister != nil {
		f.beforeRegister(f)
	}

	if f.registerErr != nil {
		return account.Record{}, f.registerErr
	}

	if _, held := f.links[[2]string{issuer, subject}]; held {
		return account.Record{}, ErrIdentityLinked
	}

	if _, taken := f.logins[account.FoldLogin(rec.Login)]; taken {
		return account.Record{}, account.ErrConflict
	}

	rec.ID = f.addLocked(rec.Login)
	f.linkLocked(rec.ID, issuer, subject)
	f.records = append(f.records, rec)

	return rec, nil
}

func (f *fakeAccounts) accountCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.byID)
}

func openRegistration(*http.Request) error { return nil }

func closedRegistration(*http.Request) error { return errors.New("registration is closed") }

func regIdentity() oidc.Identity {
	return oidc.Identity{
		Issuer: regIssuer, Subject: regSubject,
		Email: regEmail, EmailVerified: true,
		Username: "someone", IDToken: "token-that-is-not-stored",
	}
}

func regRequest(t *testing.T) *http.Request {
	t.Helper()

	return httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/login/callback", nil)
}

func newRegistrar(t *testing.T, store *fakeAccounts, allow func(*http.Request) error) *OIDCRegistrar {
	t.Helper()

	g, err := NewOIDCRegistrar(OIDCRegistrarConfig{Accounts: store, AllowRegistration: allow})
	if err != nil {
		t.Fatalf("NewOIDCRegistrar: %v", err)
	}

	return g
}

func TestNewOIDCRegistrar(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cfg  OIDCRegistrarConfig
	}{
		{"no accounts", OIDCRegistrarConfig{AllowRegistration: openRegistration}},
		{"no registration switch", OIDCRegistrarConfig{Accounts: newFakeAccounts()}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if _, err := NewOIDCRegistrar(tt.cfg); err == nil {
				t.Fatal("NewOIDCRegistrar accepted an incomplete config")
			}
		})
	}
}

func TestOIDCRegistrar_createsAndLinksTheAccount(t *testing.T) {
	t.Parallel()

	store := newFakeAccounts()
	g := newRegistrar(t, store, openRegistration)

	got, created, err := g.Resolve(regRequest(t), regIdentity())
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if !created || got.ID == "" || got.Login != regEmail {
		t.Fatalf("Resolve = %+v, created %t, want a new account with the address as login", got, created)
	}

	linked, err := store.AccountOf(t.Context(), regIssuer, regSubject)
	if err != nil || linked.ID != got.ID {
		t.Errorf("AccountOf = %+v, %v, want the new account %q", linked, err, got.ID)
	}

	if rec := store.records[0]; rec.PasswordHash != "" || rec.TOTPSecret != "" || rec.TOTPCounter != 0 {
		t.Errorf("the new account has credentials: %+v", rec)
	}
}

func TestOIDCRegistrar_secondSignInUsesTheLinkedAccount(t *testing.T) {
	t.Parallel()

	store := newFakeAccounts()
	g := newRegistrar(t, store, openRegistration)

	first, _, err := g.Resolve(regRequest(t), regIdentity())
	if err != nil {
		t.Fatalf("first Resolve: %v", err)
	}

	// Registration closes, and the email claim is gone: the linked account
	// still signs in, since neither is asked for an identity with an account.
	closed := newRegistrar(t, store, closedRegistration)
	id := regIdentity()
	id.Email, id.EmailVerified = "", false

	again, created, err := closed.Resolve(regRequest(t), id)
	if err != nil {
		t.Fatalf("second Resolve: %v", err)
	}

	if created || again != first {
		t.Errorf("second Resolve = %+v, created %t, want %+v and false", again, created, first)
	}

	if store.accountCount() != 1 {
		t.Errorf("%d accounts, want 1", store.accountCount())
	}
}

func TestOIDCRegistrar_linkedAccountOfALocalSignup(t *testing.T) {
	t.Parallel()

	store := newFakeAccounts()
	id := store.add("local@example.test")
	store.mu.Lock()
	store.linkLocked(id, regIssuer, regSubject)
	store.mu.Unlock()

	g := newRegistrar(t, store, closedRegistration)

	got, created, err := g.Resolve(regRequest(t), regIdentity())
	if err != nil || created || got.ID != id || got.Login != "local@example.test" {
		t.Fatalf("Resolve = %+v, %t, %v, want the local account %q", got, created, err, id)
	}
}

func TestOIDCRegistrar_refusals(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		allow    func(*http.Request) error
		identity func(*oidc.Identity)
		existing string
		want     error
	}{
		{
			name:  "registration closed",
			allow: closedRegistration,
			want:  ErrRegistrationClosed,
		},
		{
			name:     "email missing",
			identity: func(i *oidc.Identity) { i.Email, i.EmailVerified = "", false },
			want:     ErrEmailMissing,
		},
		{
			name:     "email missing but flagged verified",
			identity: func(i *oidc.Identity) { i.Email = "" },
			want:     ErrEmailMissing,
		},
		{
			name:     "email not verified",
			identity: func(i *oidc.Identity) { i.EmailVerified = false },
			want:     ErrEmailUnverified,
		},
		{
			name:     "email of an existing account",
			existing: regEmail,
			want:     ErrEmailTaken,
		},
		{
			name:     "email of an existing account in another case",
			existing: regEmail,
			identity: func(i *oidc.Identity) { i.Email = strings.ToUpper(regEmail) },
			want:     ErrEmailTaken,
		},
		{
			name:     "existing account in another case than the address",
			existing: "New@Example.test",
			want:     ErrEmailTaken,
		},
		{
			name:     "no subject",
			identity: func(i *oidc.Identity) { i.Subject = "" },
			want:     errLinkNoSubject,
		},
		{
			name:     "no issuer",
			identity: func(i *oidc.Identity) { i.Issuer = "" },
			want:     errLinkNoIssuer,
		},
		{
			name:     "login the store cannot hold",
			identity: func(i *oidc.Identity) { i.Email = "a:b@example.test" },
			want:     account.ErrLoginInvalid,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store := newFakeAccounts()
			if tt.existing != "" {
				store.add(tt.existing)
			}

			allow := tt.allow
			if allow == nil {
				allow = openRegistration
			}

			id := regIdentity()
			if tt.identity != nil {
				tt.identity(&id)
			}

			before := store.accountCount()
			_, created, err := newRegistrar(t, store, allow).Resolve(regRequest(t), id)

			if tt.want == nil {
				if err != nil {
					t.Fatalf("Resolve = %v, want success", err)
				}

				return
			}

			if !errors.Is(err, tt.want) || created {
				t.Fatalf("Resolve = created %t, %v, want %v", created, err, tt.want)
			}

			if store.accountCount() != before {
				t.Errorf("a refused sign in changed the accounts from %d to %d", before, store.accountCount())
			}

			if _, err := store.AccountOf(t.Context(), id.Issuer, id.Subject); !errors.Is(err, ErrNotFound) {
				t.Errorf("a refused sign in linked the identity: %v", err)
			}
		})
	}
}

// The identity of a refused address is not linked to the account that holds
// it, whatever the provider says about the address.
func TestOIDCRegistrar_emailMatchNeverLinks(t *testing.T) {
	t.Parallel()

	store := newFakeAccounts()
	existing := store.add(regEmail)
	g := newRegistrar(t, store, openRegistration)

	_, _, err := g.Resolve(regRequest(t), regIdentity())
	if !errors.Is(err, ErrEmailTaken) || !errors.Is(err, account.ErrConflict) {
		t.Fatalf("Resolve = %v, want ErrEmailTaken wrapping account.ErrConflict", err)
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	for key, id := range store.links {
		t.Errorf("link %v to %q exists, want none (account %q holds the address)", key, id, existing)
	}
}

// An address with U+212A KELVIN SIGN is not the address with the letter k, so
// it neither collides with the account of the ASCII address nor becomes its
// login.
func TestOIDCRegistrar_kelvinSignIsNoASCIILetter(t *testing.T) {
	t.Parallel()

	store := newFakeAccounts()
	store.add("kprobe@example.test")

	id := regIdentity()
	id.Email = "Kprobe@example.test"

	got, created, err := newRegistrar(t, store, openRegistration).Resolve(regRequest(t), id)
	if err != nil || !created {
		t.Fatalf("Resolve = %+v, %t, %v, want a new account", got, created, err)
	}

	if got.Login != id.Email {
		t.Errorf("login = %q, want the address as the provider verified it, %q", got.Login, id.Email)
	}

	if store.accountCount() != 2 {
		t.Errorf("%d accounts, want 2", store.accountCount())
	}
}

func TestOIDCRegistrar_registrationSwitchGetsTheRequest(t *testing.T) {
	t.Parallel()

	var seen *http.Request

	allow := func(r *http.Request) error {
		seen = r

		return nil
	}

	r := regRequest(t)
	if _, _, err := newRegistrar(t, newFakeAccounts(), allow).Resolve(r, regIdentity()); err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	if seen != r {
		t.Error("AllowRegistration did not get the request of the callback")
	}
}

func TestOIDCRegistrar_fieldsHook(t *testing.T) {
	t.Parallel()

	t.Run("folds the case and drops credentials", func(t *testing.T) {
		t.Parallel()

		store := newFakeAccounts()
		g, err := NewOIDCRegistrar(OIDCRegistrarConfig{
			Accounts: store, AllowRegistration: openRegistration,
			Fields: func(_ context.Context, id oidc.Identity) (account.Record, error) {
				return account.Record{
					ID: "chosen", Login: strings.ToLower(id.Email),
					PasswordHash: "hash", TOTPSecret: "secret", TOTPCounter: 5,
				}, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		id := regIdentity()
		id.Email = "New@Example.test"

		got, _, err := g.Resolve(regRequest(t), id)
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}

		if got.Login != "new@example.test" || got.ID == "chosen" {
			t.Errorf("Resolve = %+v, want the folded login and a store id", got)
		}

		if rec := store.records[0]; rec.PasswordHash != "" || rec.TOTPSecret != "" || rec.TOTPCounter != 0 {
			t.Errorf("the hook set credentials: %+v", rec)
		}
	})

	tests := []struct {
		name     string
		hook     func(context.Context, oidc.Identity) (account.Record, error)
		identity func(*oidc.Identity)
		want     error
	}{
		{
			name: "refusal of the hook",
			hook: func(context.Context, oidc.Identity) (account.Record, error) {
				return account.Record{}, errors.New("domain is not allowed")
			},
		},
		{
			name: "another login than the address",
			hook: func(context.Context, oidc.Identity) (account.Record, error) {
				return account.Record{Login: "someone"}, nil
			},
			want: errRegisterLogin,
		},
		{
			// Unicode folding maps U+212A KELVIN SIGN to k, so a hook that
			// lowers the address with strings.ToLower builds a login of a
			// different address. Only the ASCII letters fold.
			name: "Kelvin sign folded to an ASCII letter",
			hook: func(_ context.Context, id oidc.Identity) (account.Record, error) {
				return account.Record{Login: strings.ToLower(id.Email)}, nil
			},
			identity: func(i *oidc.Identity) { i.Email = "Kprobe@example.test" },
			want:     errRegisterLogin,
		},
		{
			name: "invalid login",
			hook: func(context.Context, oidc.Identity) (account.Record, error) {
				return account.Record{Login: " " + regEmail}, nil
			},
			want: account.ErrLoginInvalid,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store := newFakeAccounts()
			g, err := NewOIDCRegistrar(OIDCRegistrarConfig{
				Accounts: store, AllowRegistration: openRegistration, Fields: tt.hook,
			})
			if err != nil {
				t.Fatal(err)
			}

			id := regIdentity()
			if tt.identity != nil {
				tt.identity(&id)
			}

			_, created, err := g.Resolve(regRequest(t), id)
			if err == nil || created {
				t.Fatalf("Resolve = created %t, %v, want an error", created, err)
			}

			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("Resolve = %v, want %v", err, tt.want)
			}

			if store.accountCount() != 0 || store.registry != 0 {
				t.Errorf("%d accounts and %d Register calls, want none", store.accountCount(), store.registry)
			}
		})
	}
}

func TestOIDCRegistrar_storeFailures(t *testing.T) {
	t.Parallel()

	secret := errors.New("connection to db.internal failed for new@example.test")

	t.Run("lookup", func(t *testing.T) {
		t.Parallel()

		store := newFakeAccounts()
		store.lookupErr = secret

		_, _, err := newRegistrar(t, store, openRegistration).Resolve(regRequest(t), regIdentity())
		if err == nil || strings.Contains(err.Error(), "new@example.test") {
			t.Fatalf("Resolve = %v, want an error without the address", err)
		}

		if store.registry != 0 {
			t.Error("a failed lookup went on to register")
		}
	})

	t.Run("register", func(t *testing.T) {
		t.Parallel()

		store := newFakeAccounts()
		store.registerErr = secret

		_, _, err := newRegistrar(t, store, openRegistration).Resolve(regRequest(t), regIdentity())
		if err == nil || errors.Is(err, ErrEmailTaken) || strings.Contains(err.Error(), "new@example.test") {
			t.Fatalf("Resolve = %v, want a plain failure without the address", err)
		}
	})
}

// Another sign in of the same identity wins between the lookup and the
// registration. The loser finds the account of the winner and creates none.
func TestOIDCRegistrar_lostRaceSignsInAsTheWinner(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		winner func(f *fakeAccounts) string
	}{
		{
			name: "the winner took the address",
			winner: func(f *fakeAccounts) string {
				id := f.addLocked(regEmail)
				f.linkLocked(id, regIssuer, regSubject)

				return id
			},
		},
		{
			name: "the winner took the identity under another login",
			winner: func(f *fakeAccounts) string {
				id := f.addLocked("winner@example.test")
				f.linkLocked(id, regIssuer, regSubject)

				return id
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store := newFakeAccounts()

			var winner string

			store.beforeRegister = func(f *fakeAccounts) {
				winner = tt.winner(f)
				f.beforeRegister = nil
			}

			got, created, err := newRegistrar(t, store, openRegistration).Resolve(regRequest(t), regIdentity())
			if err != nil {
				t.Fatalf("Resolve: %v", err)
			}

			if created || got.ID != winner {
				t.Errorf("Resolve = %+v, created %t, want the winner %q and false", got, created, winner)
			}

			if store.accountCount() != 1 {
				t.Errorf("%d accounts, want 1", store.accountCount())
			}
		})
	}
}

// A taken address that no link of this identity explains stays a refusal after
// the second lookup.
func TestOIDCRegistrar_conflictWithoutALinkIsARefusal(t *testing.T) {
	t.Parallel()

	store := newFakeAccounts()
	store.beforeRegister = func(f *fakeAccounts) {
		// A local signup takes the address between lookup and register.
		f.addLocked(regEmail)
	}

	_, _, err := newRegistrar(t, store, openRegistration).Resolve(regRequest(t), regIdentity())
	if !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("Resolve = %v, want ErrEmailTaken", err)
	}
}

func TestOIDCRegistrar_concurrentFirstSignInsCreateOneAccount(t *testing.T) {
	t.Parallel()

	const racers = 32

	store := newFakeAccounts()
	g := newRegistrar(t, store, openRegistration)

	var (
		wg      sync.WaitGroup
		start   = make(chan struct{})
		mu      sync.Mutex
		ids     = map[string]int{}
		created int
		failed  []error
	)

	for range racers {
		wg.Add(1)

		go func() {
			defer wg.Done()

			<-start

			got, made, err := g.Resolve(regRequest(t), regIdentity())

			mu.Lock()
			defer mu.Unlock()

			if err != nil {
				failed = append(failed, err)

				return
			}

			ids[got.ID]++

			if made {
				created++
			}
		}()
	}

	close(start)
	wg.Wait()

	if len(failed) != 0 {
		t.Fatalf("%d of %d sign ins failed, first: %v", len(failed), racers, failed[0])
	}

	if created != 1 || len(ids) != 1 || store.accountCount() != 1 {
		t.Errorf("created %d, distinct accounts reached %d, accounts stored %d, want 1 each", created, len(ids), store.accountCount())
	}
}
