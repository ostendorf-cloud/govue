// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/middleware"
	"github.com/ostendorf-cloud/govue/oidc"
	"github.com/ostendorf-cloud/govue/session"
	"github.com/ostendorf-cloud/govue/themeboot"
)

// note is one item in the example's in-memory store. It exists to give the
// notes handlers something to read and write; it is example data, not a
// feature of this library.
type note struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// noteStore holds the example notes behind a mutex, scoped to the subject
// that owns each one. A real application keeps this in a database instead.
type noteStore struct {
	mu     sync.Mutex
	notes  map[string][]note
	nextID int
}

func (s *noteStore) list(subject string) []note {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]note, len(s.notes[subject]))
	copy(out, s.notes[subject])
	return out
}

func (s *noteStore) add(subject, text string) note {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.notes == nil {
		s.notes = map[string][]note{}
	}
	s.nextID++
	n := note{ID: strconv.Itoa(s.nextID), Text: text}
	s.notes[subject] = append(s.notes[subject], n)
	return n
}

// requireSession returns the session the route chain's session middleware
// read, or the api error a handler can return unchanged: unauthenticated
// without one, and unavailable when the store itself could not answer, so an
// outage is never reported as a logged out user. The session is a cookie
// session or a device session, and s.Subject is the account either way.
func (a *app) requireSession(r *http.Request) (session.Session, error) {
	s, ok, err := a.liveSession(r)
	if err != nil {
		return session.Session{}, api.Unavailable("session store is unavailable")
	}
	if !ok {
		return session.Session{}, api.Unauthenticated("log in first")
	}
	return s, nil
}

// listNotes answers the notes of whoever is logged in, scoped to their
// subject: the identity provider's stable account id, never the email or
// username either could still be reassigned to somebody else.
func (a *app) listNotes(w http.ResponseWriter, r *http.Request) error {
	s, err := a.requireSession(r)
	if err != nil {
		return err
	}
	return api.Write(w, http.StatusOK, a.notes.list(s.Subject))
}

// createNoteRequest is the body createNote decodes.
type createNoteRequest struct {
	Text string `json:"text"`
}

// createNote adds a note under the logged in subject. It is an unsafe
// method, so it only runs once the route chain's CORS, rate limit and CSRF
// checks have already passed.
func (a *app) createNote(w http.ResponseWriter, r *http.Request) error {
	s, err := a.requireSession(r)
	if err != nil {
		return err
	}
	var body createNoteRequest
	if err := api.Decode(r, &body); err != nil {
		return err
	}
	if strings.TrimSpace(body.Text) == "" {
		return api.Invalid("text must not be empty")
	}
	return api.Write(w, http.StatusCreated, a.notes.add(s.Subject, body.Text))
}

// home renders the one page this example serves that is not JSON. Its
// inline script runs only because the response's Content-Security-Policy
// carries the nonce middleware.Nonce hands back here; without reading it
// from the context, the inline tag would simply not execute under
// middleware.DefaultSecurity's policy.
func (a *app) home(w http.ResponseWriter, r *http.Request) error {
	nonce := middleware.Nonce(r.Context())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// The theme boot script goes first in the head, under the same nonce, so
	// the saved theme is on the page before the first paint.
	// themeboot.Inject adds the favicon links in the same step.
	page := fmt.Sprintf("<!doctype html><html><head><title>govue example</title></head>"+
		"<body><p>govue example application.</p>"+
		"<script nonce=%q>console.log(\"loaded under the nonce\");</script>"+
		"</body></html>", nonce)
	_, err := w.Write(themeboot.Inject([]byte(page), nonce, themeboot.WithFavicon(a.icons)))
	if err != nil {
		return fmt.Errorf("example: write home page: %w", err)
	}
	return nil
}

// oidcAccountID is the account id of a sign in through a provider. A subject
// is unique per issuer only, so the id is derived from the pair: with two
// providers the same subject at two issuers is two accounts. Each part goes
// into the hash behind its length, so no two pairs can produce one input, and
// the prefix keeps the id apart from the ids of the local accounts. The hash
// is stable, so the same pair reaches the same account on every sign in.
func oidcAccountID(issuer, subject string) string {
	h := sha256.New()
	for _, part := range []string{issuer, subject} {
		h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(part))))
		h.Write([]byte(part))
	}

	return "oidc-" + base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// loginStart begins an OIDC login: it mints the login state, signs it into
// the codec's login cookie, which carries it to the callback and expires with
// the codec's login lifetime, and redirects the browser
// to the provider. next is where the browser returns to after the callback;
// only a same site path is accepted, so this redirect can never be pointed
// off site.
//
// The handler is the one of the provider called name. The login carries that
// name, signed into the cookie, so only the callback of the same provider
// finishes it.
func (a *app) loginStart(name string) func(http.ResponseWriter, *http.Request) error {
	provider, _ := a.oidcSet.Provider(name)

	return func(w http.ResponseWriter, r *http.Request) error {
		next := r.URL.Query().Get("next")
		if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
			next = "/"
		}

		login, err := oidc.NewLogin(next)
		if err != nil {
			return api.Internal(err)
		}
		login.Provider = name
		if err := a.loginCodec.SetLoginCookie(w, login); err != nil {
			return api.Internal(err)
		}

		authURL, err := provider.AuthCodeURL(r.Context(), login)
		if err != nil {
			// oidc.Provider already logged the cause; the client only needs to
			// know a retry now will not help.
			return api.Unavailable("the identity provider is not available")
		}
		http.Redirect(w, r, authURL, http.StatusFound)
		return nil
	}
}

// signInCallback finishes the sign in the provider redirected back from: the
// cookie loginStart set is decoded and cleared first, so a replay of this
// URL finds nothing to act on, the state is checked against it, and the
// code is exchanged for the verified identity. The codec neither reads nor
// clears the login cookie of a bearer request, so such a request never
// finishes a browser's login.
//
// The handler is the one of the provider called name. A login that another
// provider started is refused before its state or its code is looked at,
// since the cookie is one for every provider and the signature alone does not
// say which provider it was for.
func (a *app) signInCallback(name string) func(http.ResponseWriter, *http.Request) error {
	provider, _ := a.oidcSet.Provider(name)

	return func(w http.ResponseWriter, r *http.Request) error {
		var login oidc.Login
		if err := a.loginCodec.ReadLoginCookie(w, r, &login); err != nil {
			return api.Unauthenticated("login expired, please try again")
		}

		if login.Provider != name || !login.MatchesState(r.URL.Query().Get("state")) {
			return api.Unauthenticated("login does not match this browser")
		}

		identity, err := provider.Exchange(r.Context(), r.URL.Query().Get("code"), login)
		if err != nil {
			return api.Unauthenticated("login could not be completed, please try again")
		}

		// An account that waits for its removal gets no session on this path
		// either. The answer is the one of a failed exchange.
		accountID := oidcAccountID(identity.Issuer, identity.Subject)
		if a.accountStore.queued(accountID) {
			return api.Unauthenticated("login could not be completed, please try again")
		}

		if _, err := a.sessions.Start(r.Context(), w, session.Session{
			Subject:  accountID,
			Username: identity.Username,
			Name:     identity.Name,
			Email:    identity.Email,
			Groups:   identity.Groups,
		}); err != nil {
			return api.Internal(err)
		}

		next := login.Next
		if next == "" {
			next = "/"
		}
		http.Redirect(w, r, next, http.StatusFound)
		return nil
	}
}

// logout ends the session the request carries. It is an unsafe method, so
// the route chain's CSRF check already ran: a logout a page cannot forge is
// exactly as much a state change as any other. A bearer request signs its
// device out and leaves the cookie alone. Without a device store a bearer
// request has no device to sign out, which is a 401, not a server error.
func (a *app) logout(w http.ResponseWriter, r *http.Request) error {
	if err := a.sessions.End(r.Context(), w, r); err != nil {
		if errors.Is(err, session.ErrDeviceToken) || errors.Is(err, session.ErrDevicesDisabled) {
			return api.Unauthenticated("the token is not valid")
		}
		return api.Internal(err)
	}
	api.NoContent(w)
	return nil
}
