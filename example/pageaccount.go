// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/accounttest"
	"github.com/ostendorf-cloud/govue/account/page"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/mail"
	"github.com/ostendorf-cloud/govue/middleware"
)

// errPageStore is what the example's page store answers for the deletion. The
// routes that call those methods are not mounted here, so nothing reaches them.
var errPageStore = errors.New("example: the account page store has no deletion tables")

// pageConfirmPath is the page of the Vue app that takes the token of a mail
// change link and posts it to the confirm route.
const pageConfirmPath = "/account/confirm-email"

// closeWait is how long close waits for the mails that were answered with a 202
// and have not left yet.
const closeWait = 5 * time.Second

// renamedLogins is the account store of the example with a login that can
// change. The conformance fake keeps the login a record was created with, so
// this wrapper holds the current login of every account itself and reads the
// record through the login it was created with. A product writes one UPDATE
// over its own accounts table, see the package doc of account/page.
type renamedLogins struct {
	*accounttest.MemoryStore

	mu      sync.Mutex
	byLogin map[string]string // current login to account id
	login   map[string]string // account id to current login
	origin  map[string]string // account id to the alias the inner store holds
	created int
}

var _ account.Store = (*renamedLogins)(nil)

func newRenamedLogins(inner *accounttest.MemoryStore) *renamedLogins {
	return &renamedLogins{
		MemoryStore: inner,
		byLogin:     map[string]string{},
		login:       map[string]string{},
		origin:      map[string]string{},
	}
}

// Create implements [account.Store].
func (s *renamedLogins) Create(ctx context.Context, rec account.Record) (account.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, taken := s.byLogin[rec.Login]; taken {
		return account.Record{}, account.ErrConflict
	}

	// The inner store keeps its record under an alias, so a login that was
	// given up is free again and the inner store never sees a clash.
	s.created++
	alias := fmt.Sprintf("account-%d", s.created)

	inner := rec
	inner.Login = alias

	created, err := s.MemoryStore.Create(ctx, inner)
	if err != nil {
		return account.Record{}, err
	}

	created.Login = rec.Login
	s.byLogin[rec.Login] = created.ID
	s.login[created.ID] = rec.Login
	s.origin[created.ID] = alias

	return created, nil
}

// FindByLogin implements [account.Store].
func (s *renamedLogins) FindByLogin(ctx context.Context, login string) (account.Record, error) {
	s.mu.Lock()
	id, ok := s.byLogin[login]
	origin := s.origin[id]
	s.mu.Unlock()

	if !ok {
		return account.Record{}, account.ErrNotFound
	}

	rec, err := s.MemoryStore.FindByLogin(ctx, origin)
	if err != nil {
		return account.Record{}, err
	}

	rec.Login = login

	return rec, nil
}

// loginTaken reports whether any account holds the login, the caller's own
// included.
func (s *renamedLogins) loginTaken(login string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, taken := s.byLogin[login]

	return taken
}

// setLogin changes the login of one account if it still holds oldLogin and
// nobody holds newLogin.
func (s *renamedLogins) setLogin(id, oldLogin, newLogin string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.login[id] != oldLogin {
		return page.ErrConflict
	}
	if _, taken := s.byLogin[newLogin]; taken {
		return page.ErrConflict
	}

	delete(s.byLogin, oldLogin)
	s.byLogin[newLogin] = id
	s.login[id] = newLogin

	return nil
}

// pageStore is a [page.Store]. The login half works over [renamedLogins]. The
// deletion half has no tables behind it, because the deletion is not mounted
// here. A product writes an adapter over its own accounts table, see the
// package doc of account/page for the schema.
type pageStore struct {
	logins *renamedLogins
}

func (s pageStore) LoginTaken(_ context.Context, login string) (bool, error) {
	return s.logins.loginTaken(login), nil
}

func (s pageStore) SetLogin(_ context.Context, id, oldLogin, newLogin string) error {
	return s.logins.setLogin(id, oldLogin, newLogin)
}

func (pageStore) QueueDeletion(context.Context, string, page.TokenHash, time.Time) (bool, time.Time, error) {
	return false, time.Time{}, errPageStore
}

func (pageStore) ClearDeletion(context.Context, page.TokenHash, time.Time) (string, error) {
	return "", errPageStore
}

func (pageStore) ClaimDeletions(context.Context, time.Time, int, time.Duration) ([]string, error) {
	return nil, errPageStore
}

func (pageStore) DeleteAccount(context.Context, string, time.Time) error { return errPageStore }

// pageTexts are the example's mails. They are placeholders like its legal
// pages: a site writes its own, in its own words and languages. The notice
// holds no token and no link, and the package never puts one into it.
func pageTexts() page.Texts {
	return page.Texts{
		Confirm: func(_, link string) mail.Message {
			return mail.Message{
				Subject: "Confirm your new login",
				Body:    "Open this link within one hour to confirm the new login:\n\n" + link + "\n",
			}
		},
		Taken: func(string) mail.Message {
			return mail.Message{
				Subject: "Somebody used this address",
				Body:    "An account asked to change its login to this address, but it is already taken.\n",
			}
		},
		Notice: func(_, newLogin string, at time.Time) mail.Message {
			return mail.Message{
				Subject: "Your login changed",
				Body: fmt.Sprintf("The login of your account is now %s since %s.\nIf this was not you, contact support.\n",
					newLogin, at.UTC().Format(time.RFC3339)),
			}
		},
	}
}

// pageConfirmURL is the absolute address of the confirm page in the mail.
func (a *app) pageConfirmURL() string {
	scheme := "https"
	if a.cfg.allowPlainHTTP {
		scheme = "http"
	}

	return scheme + "://" + a.cfg.siteHost + pageConfirmPath
}

// buildAccountPage wires the account page over the same service as the account
// handlers. It takes the one limiter value that ChangePassword was built with,
// so a wrong password on the password route or on the mail change spends the
// budget the page counts under the same key.
func (a *app) buildAccountPage(service *account.Service, logins *renamedLogins) error {
	a.pageSender = &fakeSender{}
	a.pagePending = page.NewMemoryStore(0)
	a.pageLinks = newMemoryLinks()

	handlers, err := page.New(page.Config{
		Accounts:        service,
		Store:           pageStore{logins: logins},
		CurrentIdentity: a.currentIdentity,
		AccountLimiter:  a.accountLimiter,
		Logger:          a.logger,
		TrustedOrigins:  a.cfg.allowedOrigins,
		Password:        true,

		// The OIDC link. The login cookie is the codec's, the one the sign in
		// uses, and its Link field marks a login that links. The callback route
		// sends such a login to OIDCLinkHandlers, see loginCallback. The
		// landing page is the account page of the web app.
		OIDC: &page.OIDCConfig{
			Provider: a.oidc,
			Logins:   a.loginCodec,
			Links:    a.pageLinks,
			Landing:  "/account",
		},

		// The mail change. The sender is the in memory fake, like the contact
		// form's. The pending store is per process, so a site with several
		// replicas writes its own over its database. The two mail limiters are
		// the package defaults, 50 per hour for the process and 3 per hour per
		// mailbox, and both are per process.
		Sender:     a.pageSender,
		From:       a.cfg.contactFrom,
		Pending:    a.pagePending,
		ConfirmURL: a.pageConfirmURL(),
		Texts:      pageTexts(),
		// The session carries the old login, and the passkey store the account's
		// login too. A changed login ends every session of the account, so the
		// next sign in carries the new one. A failure is logged and does not
		// undo the change.
		Changed: func(ctx context.Context, accountID, newLogin string) error {
			if a.passkeyStore != nil {
				a.passkeyStore.PutAccount(account.Identity{ID: accountID, Login: newLogin})
			}

			return a.sessions.EndAll(ctx, accountID)
		},
	})
	if err != nil {
		return fmt.Errorf("example: account page: %w", err)
	}
	a.accountPage = handlers

	return nil
}

// buildPageConfirmCORS builds the CORS handler of the mail change confirm route.
// The route is mounted outside the session chain, so it gets a handler of its
// own: the web origins, no credentials, the one method it serves. It sends no
// cookie and reads none.
func (a *app) buildPageConfirmCORS() error {
	cors, err := middleware.NewCORS(middleware.CORSConfig{
		Origins:       a.cfg.allowedOrigins,
		Methods:       []string{http.MethodPost},
		Headers:       []string{"Content-Type"},
		ExposeHeaders: []string{"Retry-After"},
	})
	if err != nil {
		return fmt.Errorf("example: ALLOWED_ORIGINS for the mail change CORS: %w", err)
	}
	a.pageConfirmCORS = cors

	return nil
}

// mountAccountPage registers the routes of the account page. The signed in
// routes sit behind the session chain like the other routes of a signed in
// account. The mail change checks the current password, so it takes the
// stricter chain of those routes.
//
// The confirm route sits outside both chains. The link in the mail is often
// opened on another device, where no session and no CSRF token exist, and the
// session middleware would answer a stray Authorization header with 401. The
// handler checks the origin itself, and the general rate limit stays in front.
func (a *app) mountAccountPage(mux *http.ServeMux, route, checked func(http.Handler) http.Handler) {
	mux.Handle("GET "+accountPrefix+"/info", route(a.accountPage.Info()))
	mux.Handle("POST "+accountPrefix+"/email", checked(a.accountPage.Email()))
	// The link start checks no password, so the general chain is enough. The
	// finish is the shared GET /login/callback, see loginCallback.
	mux.Handle("POST "+accountPrefix+"/oidc/link", route(a.accountPage.OIDCLink()))

	// CORS first, as on the contact routes: a cross origin page must be allowed
	// to read the answer, and a preflight needs a pattern of its own or it falls
	// to the catch-all, which answers with credentials.
	confirm := func(h http.Handler) http.Handler {
		return middleware.Chain(h, a.pageConfirmCORS.Middleware, a.rateLimit.Middleware)
	}
	notAllowed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.WriteError(w, r, api.New(http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed"))
	})
	mux.Handle("OPTIONS "+accountPrefix+"/email/confirm", confirm(notAllowed))
	mux.Handle("POST "+accountPrefix+"/email/confirm", confirm(a.accountPage.EmailConfirm()))
}
