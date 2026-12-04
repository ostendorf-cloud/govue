// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/accounttest"
	"github.com/ostendorf-cloud/govue/account/page"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/mail"
	"github.com/ostendorf-cloud/govue/middleware"
	"github.com/ostendorf-cloud/govue/oidc"
)

// errQueuedAccount is what a sign in of an account with a queued deletion
// answers inside the example. No path reaches a session for such an account.
var errQueuedAccount = errors.New("example: the account is queued for deletion")

const (
	// pageConfirmPath is the page of the Vue app that takes the token of a mail
	// change link and posts it to the confirm route.
	pageConfirmPath = "/account/confirm-email"

	// pageRevokePath is the page of the Vue app that takes the token of a
	// deletion notice and posts it to the revoke route.
	pageRevokePath = "/account/revoke-deletion"
)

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

	mu sync.Mutex

	// deletions is the queue of accounts that wait for their removal. Every
	// way in refuses such an account, see FindByLogin and currentIdentity.
	deletions *page.MemoryDeletions

	// byLogin is keyed by account.FoldLogin of the login, so two logins that
	// differ only in the case of an ASCII letter are one login. login keeps the
	// login as it was given.
	byLogin map[string]string // folded current login to account id
	login   map[string]string // account id to current login
	origin  map[string]string // account id to the alias the inner store holds
	created int

	// removed runs after an account is given up, with its id. The links of the
	// identities set it, so they leave with the account.
	removed func(id string)
}

var _ account.Store = (*renamedLogins)(nil)

func newRenamedLogins(inner *accounttest.MemoryStore) *renamedLogins {
	s := &renamedLogins{
		MemoryStore: inner,
		byLogin:     map[string]string{},
		login:       map[string]string{},
		origin:      map[string]string{},
	}
	s.deletions = page.NewMemoryDeletions(s.remove)

	return s
}

// remove gives up the account: its login is free again and its identity links
// are gone, so the same identity can register a new account. The deletion
// queue calls it once, when the job removes the account. A product runs a
// DELETE over its own accounts table, with a foreign key that removes the link
// rows.
func (s *renamedLogins) remove(_ context.Context, id string) error {
	s.mu.Lock()
	delete(s.byLogin, account.FoldLogin(s.login[id]))
	delete(s.login, id)
	delete(s.origin, id)
	s.mu.Unlock()

	// The links have a lock of their own, taken before this one by Register.
	// It is taken here after this one is released, so the order holds.
	if s.removed != nil {
		s.removed(id)
	}

	return nil
}

// queued reports whether the account waits for its removal.
func (s *renamedLogins) queued(id string) bool { return s.deletions.Queued(id) }

// Create implements [account.Store].
func (s *renamedLogins) Create(ctx context.Context, rec account.Record) (account.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	key := account.FoldLogin(rec.Login)
	if _, taken := s.byLogin[key]; taken {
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
	s.byLogin[key] = created.ID
	s.login[created.ID] = rec.Login
	s.origin[created.ID] = alias

	return created, nil
}

// FindByLogin implements [account.Store].
func (s *renamedLogins) FindByLogin(ctx context.Context, login string) (account.Record, error) {
	s.mu.Lock()
	id, ok := s.byLogin[account.FoldLogin(login)]
	origin := s.origin[id]
	current := s.login[id]
	s.mu.Unlock()

	// A queued account cannot sign in: the password path finds nothing, the
	// same answer as for an unknown login.
	if !ok || s.queued(id) {
		return account.Record{}, account.ErrNotFound
	}

	rec, err := s.MemoryStore.FindByLogin(ctx, origin)
	if err != nil {
		return account.Record{}, err
	}

	rec.Login = current

	return rec, nil
}

// loginOf returns the current login of an account, and false for an account
// that does not exist or was given up.
func (s *renamedLogins) loginOf(id string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	login, ok := s.login[id]

	return login, ok
}

// hasPassword reports whether the account holds a password hash. An unknown
// account reports false, so a caller that guards the last sign in method fails
// closed. It takes the lock of this store for the lookup of the alias only and
// reads the record after it is released, and it never reaches the deletion
// queue, so it adds no edge to the lock order of the queue.
func (s *renamedLogins) hasPassword(ctx context.Context, id string) bool {
	s.mu.Lock()
	origin, ok := s.origin[id]
	s.mu.Unlock()

	if !ok {
		return false
	}

	rec, err := s.MemoryStore.FindByLogin(ctx, origin)

	return err == nil && rec.PasswordHash != ""
}

// loginTaken reports whether any account holds the login, the caller's own
// included.
func (s *renamedLogins) loginTaken(login string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, taken := s.byLogin[account.FoldLogin(login)]

	return taken
}

// setLogin changes the login of one account if it still holds oldLogin and
// nobody holds newLogin.
func (s *renamedLogins) setLogin(id, oldLogin, newLogin string) error {
	// A queued account keeps its login: the revoke needs it, and the job
	// removes it. The queue is asked before mu is taken. DeleteAccount holds the
	// lock of the queue while it calls remove, which takes mu, so mu must never
	// be held while the queue is asked. Queueing does not take mu either, so the
	// answer is no staler here than under it.
	if s.queued(id) {
		return page.ErrConflict
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.login[id] != oldLogin {
		return page.ErrConflict
	}
	if _, taken := s.byLogin[account.FoldLogin(newLogin)]; taken {
		return page.ErrConflict
	}

	delete(s.byLogin, account.FoldLogin(oldLogin))
	s.byLogin[account.FoldLogin(newLogin)] = id
	s.login[id] = newLogin

	return nil
}

// pageStore is a [page.Store]. The login half works over [renamedLogins]. The
// deletion half is the in memory queue of the package, which [renamedLogins]
// holds next to its accounts. A product writes an adapter over its own
// accounts table, see the package doc of account/page for the schema.
type pageStore struct {
	*page.MemoryDeletions

	logins *renamedLogins
}

func (s pageStore) LoginTaken(_ context.Context, login string) (bool, error) {
	return s.logins.loginTaken(login), nil
}

func (s pageStore) SetLogin(_ context.Context, id, oldLogin, newLogin string) error {
	return s.logins.setLogin(id, oldLogin, newLogin)
}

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
		Deletion: func(_, link string, due time.Time) mail.Message {
			return mail.Message{
				Subject: "Your account will be deleted",
				Body: fmt.Sprintf("The account is deleted on %s.\nOpen this link before then to keep it:\n\n%s\n"+
					"If you did not ask for this, open the link and change your password.\n",
					due.UTC().Format(time.RFC3339), link),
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

// pageRevokeURL is the absolute address of the revoke page in the deletion
// notice.
func (a *app) pageRevokeURL() string {
	scheme := "https"
	if a.cfg.allowPlainHTTP {
		scheme = "http"
	}

	return scheme + "://" + a.cfg.siteHost + pageRevokePath
}

// deleteAccountData is the site's removal of its own data of an account, and
// the one thing the deletion job calls before the account itself. The example
// holds no data besides its sessions, so it ends them. It must tolerate a
// repeat: the job can run twice over the same account.
func (a *app) deleteAccountData(ctx context.Context, accountID string) error {
	return a.sessions.EndAll(ctx, accountID)
}

// errRegistrationClosed is what the registration switch answers while the
// application keeps its registration closed.
var errRegistrationClosed = errors.New("example: registration is closed")

// allowRegistration is the registration switch of the first sign in through a
// provider. It follows ALLOW_SIGNUP, the setting that also decides whether the
// local signup route is mounted, see mountAccounts. The two are separate gates
// that read one setting: the route is absent when the setting is off, and this
// function answers the callback. An application with another policy writes its
// own function here, for example one that reads a setting of the site, and
// passes the same one as account.HandlerConfig.AllowSignup so that both ways in
// follow it.
func (a *app) allowRegistration(*http.Request) error {
	if a.cfg.allowSignup {
		return nil
	}

	return errRegistrationClosed
}

// buildAccountPage wires the account page over the same service as the account
// handlers. It takes the one limiter value that ChangePassword was built with,
// so a wrong password on the password route or on the mail change spends the
// budget the page counts under the same key.
func (a *app) buildAccountPage(service *account.Service, logins *renamedLogins) error {
	a.pageSender = &fakeSender{}
	a.pagePending = page.NewMemoryStore(0)
	a.pageLinks = newMemoryLinks(logins)

	// The first sign in through a provider creates a local account when the
	// site allows it. The switch follows ALLOW_SIGNUP like the local signup
	// route, which mountAccounts mounts only when it is set, and the account
	// is the address the provider verified, in lower case. An identity whose
	// address an account holds is refused and never linked.
	registrar, err := page.NewOIDCRegistrar(page.OIDCRegistrarConfig{
		Accounts:          a.pageLinks,
		AllowRegistration: a.allowRegistration,
		Fields: func(_ context.Context, id oidc.Identity) (account.Record, error) {
			return account.Record{Login: account.FoldLogin(id.Email)}, nil
		},
	})
	if err != nil {
		return fmt.Errorf("example: registration through a provider: %w", err)
	}
	a.registrar = registrar

	handlers, err := page.New(page.Config{
		Accounts:        service,
		Store:           pageStore{MemoryDeletions: logins.deletions, logins: logins},
		CurrentIdentity: a.currentIdentity,
		AccountLimiter:  a.accountLimiter,
		Logger:          a.logger,
		TrustedOrigins:  a.cfg.allowedOrigins,
		Password:        true,

		// The OIDC link. The login cookie is the codec's, the one the sign in
		// uses, and its Link field marks a login that links. The callback route
		// of each provider sends such a login to OIDCLinkSetHandlers, see
		// loginCallback. The info route names the providers, so the page shows
		// one button each. The landing page is the account page of the web app.
		OIDC: &page.OIDCConfig{
			Providers: a.oidcSet,
			Logins:    a.loginCodec,
			Links:     a.pageLinks,
			Landing:   "/account",

			// The list and the unlink. The same value is the adapter of both,
			// so the check of the last sign in method and the removal run
			// under one lock, see memoryLinks.Unlink.
			Identities: a.pageLinks,

			// The audit of a link and an unlink. It gets the account id and the
			// kind of change, never an issuer, a subject or a label, and it
			// runs after the change stands. A site writes its audit table here.
			Changed: func(ctx context.Context, accountID string, change page.OIDCChange) error {
				a.logger.LogAttrs(ctx, slog.LevelInfo, "audit: sign in method changed",
					slog.String("account_id", accountID), slog.String("change", string(change)))

				return nil
			},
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

		// The deletion with a grace period of seven days. The revoke link goes
		// to a page of the web app. The job that removes the accounts is
		// page.RunDeletions, run by a CronJob of the site, see the README.
		DeleteData: a.deleteAccountData,
		RevokeURL:  a.pageRevokeURL(),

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
// The confirm and the revoke route sit outside both chains. The link in the mail is often
// opened on another device, where no session and no CSRF token exist, and the
// session middleware would answer a stray Authorization header with 401. The
// handler checks the origin itself, and the general rate limit stays in front.
func (a *app) mountAccountPage(mux *http.ServeMux, route, checked func(http.Handler) http.Handler) {
	mux.Handle("GET "+accountPrefix+"/info", route(a.accountPage.Info()))
	mux.Handle("POST "+accountPrefix+"/email", checked(a.accountPage.Email()))
	// The link start checks no password, so the general chain is enough. The
	// finish is the shared GET /login/callback, see loginCallback.
	mux.Handle("POST "+accountPrefix+"/oidc/link", route(a.accountPage.OIDCLink()))
	// The unlink checks the current password, so it takes the stricter chain.
	// A passwordless account answers 403 like a wrong password, and the last
	// sign in method of such an account stays.
	mux.Handle("POST "+accountPrefix+"/oidc/unlink", checked(a.accountPage.OIDCUnlink()))
	// The deletion checks the current password, so it takes the stricter chain.
	// A repeat of the request answers 401, because the queued account has no
	// session any more.
	mux.Handle("POST "+accountPrefix+"/delete", checked(a.accountPage.Delete()))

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

	// The revoke link opens on any device like the confirm link, so it sits
	// outside both chains as well, behind the same CORS handler and the
	// general limit.
	mux.Handle("OPTIONS "+accountPrefix+"/delete/revoke", confirm(notAllowed))
	mux.Handle("POST "+accountPrefix+"/delete/revoke", confirm(a.accountPage.DeleteRevoke()))
}
