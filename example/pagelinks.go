// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/page"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/oidc"
)

// mountLogins mounts the login and the callback of every provider: GET
// /login/<name> and GET /login/<name>/callback, the paths oidc.LoginPath and
// oidc.CallbackPath name. The names are checked by oidc.NewSet, so a pattern
// built from one is a plain path.
//
// A site that set the single provider variables has one provider called
// oidc.LegacyName. Its old routes, GET /login and GET /login/callback, stay
// mounted for it, so a redirect URL registered at the provider keeps working.
// They run the same handlers, and the login binds to the same name.
func (a *app) mountLogins(mux *http.ServeMux, route func(http.Handler) http.Handler) {
	for _, name := range a.oidcSet.Names() {
		start := route(api.Handle(a.loginStart(name)))
		callback := route(api.Handle(a.loginCallback(name)))

		mux.Handle("GET "+oidc.LoginPath(name), start)
		mux.Handle("GET "+oidc.CallbackPath(name), callback)

		if name == oidc.LegacyName {
			mux.Handle("GET /login", start)
			mux.Handle("GET /login/callback", callback)
		}
	}
}

// memoryLinks is the linked identities of this example, in memory. A site keeps
// them in its own table with a unique key over the issuer and the subject, so
// that two accounts cannot hold one identity even in a race.
//
// It is also the [page.OIDCAccounts] of the registration. Register holds the
// lock of the links while the account is created, so the account and its link
// appear together, and of two first sign ins of one identity exactly one
// creates an account. The lock order is the links first, then the logins. A
// site does this in one transaction over its accounts table and a link table
// with a unique key over the issuer and the subject.
type memoryLinks struct {
	logins *renamedLogins

	mu       sync.Mutex
	owner    map[identity]string
	accounts map[string]bool

	// handles holds the opaque handle of each link, the one value the account
	// page sees of it. It is random, so it says nothing about the subject.
	handles map[identity]string
}

var (
	_ page.OIDCAccounts   = (*memoryLinks)(nil)
	_ page.OIDCIdentities = (*memoryLinks)(nil)
)

// identity is what the provider vouches for: the pair of issuer and subject.
// A mail address is never part of it.
type identity struct{ issuer, subject string }

func newMemoryLinks(logins *renamedLogins) *memoryLinks {
	m := &memoryLinks{
		logins:   logins,
		owner:    map[identity]string{},
		accounts: map[string]bool{},
		handles:  map[identity]string{},
	}
	if logins != nil {
		logins.removed = m.dropAccount
	}

	return m
}

// dropAccount removes every link of an account that was removed, so each of
// its identities can register again.
func (m *memoryLinks) dropAccount(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for key, owner := range m.owner {
		if owner == id {
			delete(m.owner, key)
			delete(m.handles, key)
		}
	}

	delete(m.accounts, id)
}

// add records the link of an identity to an account with a new handle. The
// caller holds m.mu.
func (m *memoryLinks) add(key identity, id string) {
	m.owner[key] = id
	m.handles[key] = rand.Text()
	m.accounts[id] = true
}

// AccountOf returns the account that holds the identity. An account that waits
// for its removal is unknown, like on every other sign in path.
func (m *memoryLinks) AccountOf(_ context.Context, issuer, subject string) (account.Identity, error) {
	m.mu.Lock()
	id, ok := m.owner[identity{issuer: issuer, subject: subject}]
	m.mu.Unlock()

	if !ok || m.logins.queued(id) {
		return account.Identity{}, page.ErrNotFound
	}

	login, ok := m.logins.loginOf(id)
	if !ok {
		return account.Identity{}, page.ErrNotFound
	}

	return account.Identity{ID: id, Login: login}, nil
}

// Register creates the account and links the identity to it in one step.
func (m *memoryLinks) Register(ctx context.Context, rec account.Record, issuer, subject string) (account.Record, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := identity{issuer: issuer, subject: subject}
	if _, held := m.owner[key]; held {
		return account.Record{}, page.ErrIdentityLinked
	}

	created, err := m.logins.Create(ctx, rec)
	if err != nil {
		return account.Record{}, fmt.Errorf("example: create the account: %w", err)
	}

	m.add(key, created.ID)

	return created, nil
}

// Linked reports whether the account has a linked identity.
func (m *memoryLinks) Linked(_ context.Context, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.accounts[id], nil
}

// Link adds the identity to the account. It reports false when another account
// holds it, and true when this account already does.
func (m *memoryLinks) Link(_ context.Context, id, issuer, subject string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	key := identity{issuer: issuer, subject: subject}
	if held, ok := m.owner[key]; ok {
		return held == id, nil
	}

	m.add(key, id)

	return true, nil
}

// Identities lists the links of the account, each with its handle and issuer.
// The order is by handle, so two calls without a change answer alike.
func (m *memoryLinks) Identities(_ context.Context, id string) ([]page.OIDCIdentity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out := []page.OIDCIdentity{}

	for key, owner := range m.owner {
		if owner == id {
			out = append(out, page.OIDCIdentity{ID: m.handles[key], Issuer: key.issuer})
		}
	}

	slices.SortFunc(out, func(a, b page.OIDCIdentity) int { return strings.Compare(a.ID, b.ID) })

	return out, nil
}

// Unlink removes the link the handle names from the account. The check of the
// last sign in method and the removal run under one hold of the lock, so two
// unlinks of the last two links of an account without a password cannot both
// stand. The password is read under the same hold, in the order the links
// first, then the logins, like Register. A product does this in one
// transaction, with the account row locked.
//
// An unknown handle and the handle of another account are one answer,
// page.ErrNotFound.
func (m *memoryLinks) Unlink(ctx context.Context, id, handle string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var (
		target identity
		found  bool
		held   int
	)

	for key, owner := range m.owner {
		if owner != id {
			continue
		}

		held++

		if m.handles[key] == handle {
			target, found = key, true
		}
	}

	if !found {
		return page.ErrNotFound
	}

	if held == 1 && (m.logins == nil || !m.logins.hasPassword(ctx, id)) {
		return page.ErrLastMethod
	}

	delete(m.owner, target)
	delete(m.handles, target)

	if held == 1 {
		delete(m.accounts, id)
	}

	return nil
}

// loginCallback is the callback route of the provider called name. The signed
// login cookie says which flow it finishes: a login the account page started
// has Link set and goes to the link handlers of this provider, which link the
// identity to the account of the current session and start no session. Any
// other login, and a request without a valid cookie, goes to the sign in.
//
// Both flows refuse a login that another provider started, so the choice here
// is never what keeps providers apart.
//
// The cookie is read here into a writer that is thrown away, so this read adds
// no clearing cookie to the answer. The chosen flow reads the cookie again
// from the request, which still carries it, and clears it itself. The link
// finish reads it twice, so its answer may carry more than one clearing cookie.
func (a *app) loginCallback(name string) func(http.ResponseWriter, *http.Request) error {
	signIn := a.signInCallback(name)

	return func(w http.ResponseWriter, r *http.Request) error {
		var login oidc.Login
		if err := a.loginCodec.ReadLoginCookie(discardWriter{}, r, &login); err == nil && login.Link {
			a.accountPage.OIDCLinkSetHandlers().Callback(name).ServeHTTP(w, r)

			return nil
		}

		return signIn(w, r)
	}
}

// discardWriter takes the headers of a read whose answer nobody wants.
type discardWriter struct{}

func (discardWriter) Header() http.Header         { return http.Header{} }
func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }
func (discardWriter) WriteHeader(int)             {}
