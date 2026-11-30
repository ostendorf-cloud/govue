// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"net/http"
	"sync"

	"github.com/ostendorf-cloud/govue/oidc"
)

// memoryLinks is the linked identities of this example, in memory. A site keeps
// them in its own table with a unique key over the issuer and the subject, so
// that two accounts cannot hold one identity even in a race.
type memoryLinks struct {
	mu       sync.Mutex
	owner    map[identity]string
	accounts map[string]bool
}

// identity is what the provider vouches for: the pair of issuer and subject.
// A mail address is never part of it.
type identity struct{ issuer, subject string }

func newMemoryLinks() *memoryLinks {
	return &memoryLinks{owner: map[identity]string{}, accounts: map[string]bool{}}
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

	m.owner[key] = id
	m.accounts[id] = true

	return true, nil
}

// loginCallback is the one callback route of the example. The signed login
// cookie says which flow it finishes: a login the account page started has
// Link set and goes to the link handlers, which link the identity to the
// account of the current session and start no session. Any other login, and a
// request without a valid cookie, goes to the sign in.
//
// The cookie is read here into a writer that is thrown away, so this read adds
// no clearing cookie to the answer. The chosen flow reads the cookie again
// from the request, which still carries it, and clears it itself. The link
// finish reads it twice, so its answer may carry more than one clearing cookie.
func (a *app) loginCallback(w http.ResponseWriter, r *http.Request) error {
	var login oidc.Login
	if err := a.loginCodec.ReadLoginCookie(discardWriter{}, r, &login); err == nil && login.Link {
		a.accountPage.OIDCLinkHandlers().Callback().ServeHTTP(w, r)

		return nil
	}

	return a.signInCallback(w, r)
}

// discardWriter takes the headers of a read whose answer nobody wants.
type discardWriter struct{}

func (discardWriter) Header() http.Header         { return http.Header{} }
func (discardWriter) Write(p []byte) (int, error) { return len(p), nil }
func (discardWriter) WriteHeader(int)             {}
