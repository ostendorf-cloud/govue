// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"net/http"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/accounttest"
	"github.com/ostendorf-cloud/govue/account/page"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/internal/bearer"
	"github.com/ostendorf-cloud/govue/middleware"
	"github.com/ostendorf-cloud/govue/ratelimit"
	"github.com/ostendorf-cloud/govue/session"
)

// accountIssuer is the name an authenticator app groups the TOTP entry under.
const accountIssuer = "govue example"

// accountPrefix is where the account routes live, under the base URL the Vue
// client defaults to.
const accountPrefix = "/api/v1/account"

// buildAccounts wires local accounts: the service over an in memory store, the
// handlers with the session callbacks, and the stricter rate limit of the
// routes that check a password.
//
// The store is the conformance fake, so every account is gone on a restart. A
// product writes an adapter over its own tables and runs the accounttest suite
// against it. account imports nothing from session: this function is where
// the two meet, in three callbacks.
func (a *app) buildAccounts() error {
	hasher, err := account.NewHasher(account.HasherConfig{})
	if err != nil {
		return fmt.Errorf("example: password hasher: %w", err)
	}

	accounts := accounttest.NewMemoryStore(accounttest.MemoryConfig{})
	// The mail change renames a login, which the conformance fake cannot do.
	// Every reader of a login goes through this wrapper.
	logins := newRenamedLogins(accounts)
	a.accountStore = logins
	a.recovery = accounttest.NewMemoryRecoveryStore()
	pending, err := account.NewMemoryPendingStore(account.MemoryPendingConfig{Now: a.cfg.now})
	if err != nil {
		return fmt.Errorf("example: pending login store: %w", err)
	}
	service, err := account.NewService(account.ServiceConfig{
		Store:  logins,
		Hasher: hasher,
		Issuer: accountIssuer,
		// A password change ends every session of the account, device
		// sessions included, because EndAll asks both stores.
		EndSessions: func(ctx context.Context, accountID string) error {
			return a.sessions.EndAll(ctx, accountID)
		},
		Logger: a.logger,
		Now:    a.cfg.now,
		// The pending logins of the two step login live in memory, on one
		// replica. A product with several replicas sets a shared store.
		Pending: pending,
		// Recovery codes are on. A password step alone never signs in:
		// AllowPasswordOnly stays off, so an account with no second factor
		// gets 403 no_second_factor.
		Recovery: a.recovery,
		// The passkey store is built after the service, so the lookup reads it
		// when called. Without PASSKEY_RP_ID no account holds a passkey.
		HasPasskey: a.hasPasskey,
		OnRecoveryCodeUsed: func(ctx context.Context, _ account.Identity, left int) {
			// The owner hears about it through a channel of the product. The
			// line holds the count and no code and no login.
			a.logger.InfoContext(ctx, "example: owner notice for a used recovery code", "codes_left", left)
		},
	})
	if err != nil {
		return fmt.Errorf("example: account service: %w", err)
	}

	a.accountLimiter = page.DefaultAccountLimiter()

	handlers, err := account.NewHandlers(account.HandlerConfig{
		Service: service,
		// The account id is the session's subject, whatever the login path.
		// An account created at the first sign in through a provider is a
		// local account like any other, so it has the same kind of id and the
		// two never share an id by chance. A product that gives the provider
		// accounts their own table prefixes one of the two, for example
		// "local:", because both share the subject namespace that EndAll keys
		// on.
		StartSession: a.startSession,
		EndSession: func(ctx context.Context, w http.ResponseWriter, r *http.Request) error {
			return a.sessions.End(ctx, w, r)
		},
		CurrentIdentity: a.currentIdentity,
		// The same origins the CSRF protector trusts.
		TrustedOrigins: a.cfg.allowedOrigins,
		// The wrong password budget of an account, shared with the account
		// page below: one limiter value, one budget.
		AccountLimiter: a.accountLimiter,
		// The pending login cookie follows the passkey cookies: a plain HTTP
		// loopback development drops the prefix and Secure.
		AllowPlainHTTP: a.cfg.allowPlainHTTP,
	})
	if err != nil {
		return fmt.Errorf("example: account handlers: %w", err)
	}
	a.accounts = handlers

	if err := a.buildAccountPage(service, logins); err != nil {
		return err
	}

	if err := a.buildDevices(service); err != nil {
		return err
	}
	if err := a.buildPasskeys(logins); err != nil {
		return err
	}

	a.authLimiter = ratelimit.New(a.cfg.authRateLimitBurst, a.cfg.authRateLimitPer, maxRateLimitKeys)
	authRateLimit, err := middleware.NewRateLimit(middleware.RateLimitConfig{Limiter: a.authLimiter, ClientIP: a.clientIPs})
	if err != nil {
		return fmt.Errorf("example: auth rate limit: %w", err)
	}
	a.authRateLimit = authRateLimit

	return nil
}

// liveSession is the one lookup of the session on a request: the notes, the
// account page, the passkeys and the device routes all go through it. A queued
// account has no session. The deletion ended them, and one that survived a
// failed EndAll answers like none, so the sign out is never the only guard.
// The error is a session store that could not answer.
func (a *app) liveSession(r *http.Request) (session.Session, bool, error) {
	if err := session.ErrorFromContext(r.Context()); err != nil {
		return session.Session{}, false, err
	}
	s, ok := session.FromContext(r.Context())
	if !ok || a.accountStore.queued(s.Subject) {
		return session.Session{}, false, nil
	}

	return s, true, nil
}

// liveOnly is the middleware of the library routes that read the session
// themselves, the device routes of devicehttp. It answers 401 for the session
// of a queued account before the handler runs, and passes everything else on,
// a store outage included, for the handler to answer.
func (a *app) liveOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s, has := session.FromContext(r.Context()); has && a.accountStore.queued(s.Subject) {
			api.WriteError(w, r, api.Unauthenticated("log in first"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// currentIdentity is the account of the session on the request. The account
// handlers and the account page share it.
func (a *app) currentIdentity(r *http.Request) (account.Identity, bool, error) {
	s, ok, err := a.liveSession(r)
	if err != nil || !ok {
		return account.Identity{}, false, err
	}

	return account.Identity{ID: s.Subject, Login: s.Username}, true, nil
}

// startSession turns a verified identity into a cookie session. The account
// handlers and the passkey handlers share it, so a password and TOTP login and
// a passkey login start the same session.
func (a *app) startSession(ctx context.Context, w http.ResponseWriter, r *http.Request, id account.Identity) error {
	// The one place every sign in meets: a queued account gets no session, on
	// the passkey path either.
	if a.accountStore.queued(id.ID) {
		return errQueuedAccount
	}

	// A login does not end the session the request already carries, so
	// logging in as B while logged in as A would leave A alive. A request the
	// session layer classifies as bearer is left alone: it gets no cookie
	// session anyway, and End would sign its device out. That is the
	// classification Manager.End and Start use. Any other Authorization
	// header, a Basic one from a proxy for instance, is an ordinary cookie
	// request.
	//
	// If ending the old session fails, no new one is started and the login
	// answers an opaque 500: failing closed beats a second live session. The
	// code is consumed by then, so the person logs in again with the next
	// one.
	if kind, _ := bearer.Classify(r.Header); kind == bearer.None {
		if err := a.sessions.End(ctx, w, r); err != nil {
			return err
		}
	}
	if a.passkeyStore != nil {
		// The memory store learns the account's login here, the way a SQL
		// adapter joins the account table. Every passkey registration needs
		// a session, so the account passed through this function before.
		a.passkeyStore.PutAccount(id)
	}
	_, err := a.sessions.Start(ctx, w, session.Session{Subject: id.ID, Username: id.Login})
	return err
}

// hasPasskey is ServiceConfig.HasPasskey: whether the account holds a passkey.
// It is false for every account while passkeys are off.
func (a *app) hasPasskey(ctx context.Context, accountID string) (bool, error) {
	if a.passkeyStore == nil {
		return false, nil
	}
	creds, err := a.passkeyStore.Credentials(ctx, accountID)
	if err != nil {
		return false, fmt.Errorf("example: passkey lookup: %w", err)
	}

	return len(creds) > 0, nil
}

// mountAccounts registers the account routes. route is the chain every
// handler runs in, and checked adds the stricter limit in front of the routes
// that check a password: login, TOTP confirmation, password change and signup.
// A guess costs an Argon2id derivation and the hasher has few slots, so one
// client must not be able to use them all.
//
// The two step login sits next to the one shot login, which stays as it is:
// login/password, login/totp, login/recovery and recovery-codes under the
// account prefix. Each checks a password or a code, so each runs in checked.
// The example always configures a recovery store, so it always mounts the
// recovery routes. Without one the handlers answer 404 on their own.
// The passkey second step is mounted with the passkey routes.
//
// Signup is mounted only when the application opens registration, which is
// the product's decision. A closed signup is a route that does not exist.
func (a *app) mountAccounts(mux *http.ServeMux, route, checked func(http.Handler) http.Handler) {
	mux.Handle("POST "+accountPrefix+"/login", checked(a.accounts.Login()))
	mux.Handle("POST "+accountPrefix+"/login/password", checked(a.accounts.LoginPassword()))
	mux.Handle("POST "+accountPrefix+"/login/totp", checked(a.accounts.LoginTOTP()))
	mux.Handle("POST "+accountPrefix+"/login/recovery", checked(a.accounts.LoginRecovery()))
	mux.Handle("POST "+accountPrefix+"/recovery-codes", checked(a.accounts.ReplaceRecoveryCodes()))
	mux.Handle("POST "+accountPrefix+"/confirm", checked(a.accounts.ConfirmTOTP()))
	mux.Handle("POST "+accountPrefix+"/password", checked(a.accounts.ChangePassword()))
	mux.Handle("POST "+accountPrefix+"/logout", route(a.accounts.Logout()))
	if a.cfg.allowSignup {
		mux.Handle("POST "+accountPrefix+"/signup", checked(a.accounts.Signup()))
	}
}
