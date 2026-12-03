// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/oidc"
)

// Errors of [OIDCRegistrar.Resolve]. Every one of them is a refusal of this
// sign in, not a failure of a store, and none of them holds an address or a
// subject. They reach the log of the site's callback and never a client: the
// callback answers every one of them the same way, so a visitor learns
// nothing about the accounts of the site.
var (
	// ErrRegistrationClosed means [OIDCRegistrarConfig.AllowRegistration]
	// refused. The error it returned is wrapped.
	ErrRegistrationClosed = errors.New("page: registration through a provider is closed")

	// ErrEmailMissing means the verified token has no email claim, so no
	// account can be created from it.
	ErrEmailMissing = errors.New("page: the identity has no email address")

	// ErrEmailUnverified means the token carries an email claim the provider
	// did not mark as verified. Such an address proves nothing about who
	// holds it.
	ErrEmailUnverified = errors.New("page: the email address of the identity is not verified")

	// ErrEmailTaken means an account already holds the address as its login.
	// The identity is not linked to it: an address alone never gives access
	// to an account. The person signs in with the account's own login and
	// links the provider from the account page. It wraps [account.ErrConflict].
	ErrEmailTaken = errors.New("page: an account already holds the email address of the identity")

	// ErrIdentityLinked is what [OIDCAccounts.Register] answers when another
	// account holds the issuer and subject pair already, which is the case
	// when two first sign ins of one identity run together.
	ErrIdentityLinked = errors.New("page: the identity is already linked to an account")
)

// OIDCAccounts is what the registration needs from the site's tables, next to
// [account.Store]: the account behind an identity, and the creation of an
// account together with its link. The identity is the pair of issuer and
// subject, never a mail address. Every method must be safe for concurrent use,
// and an error text must not carry a login or a subject.
//
// An adapter over SQL keeps the pair in a table with a unique key over issuer
// and subject, and the account id in a column of that table. A foreign key
// that removes the rows with the account keeps the lifecycle in one place.
//
// The links live and die with the account. When the site removes an account,
// for example in [Store.DeleteAccount], it removes every link of that
// account in the same step. A link that outlives its account leaves the
// identity without a way in: [OIDCAccounts.Register] answers
// [ErrIdentityLinked] for it forever and no account can be created for it.
//
// The login uniqueness of the store should fold case with [account.FoldLogin],
// so that an address that differs from a held login only in the case of its
// ASCII letters is a conflict.
type OIDCAccounts interface {
	// AccountOf returns the account that holds the identity, with its current
	// login, or [ErrNotFound]. An account that must not sign in, because its
	// deletion is queued or the site disabled it, answers [ErrNotFound] like
	// an unknown one.
	AccountOf(ctx context.Context, issuer, subject string) (account.Identity, error)

	// Register creates the account and links the identity to it in one step,
	// so that no account is left without its link and no link without its
	// account. It ignores rec.ID, as [account.Store.Create] does, and returns
	// the record with the ID filled. A login that is taken answers
	// [account.ErrConflict], and an identity that another account holds
	// answers [ErrIdentityLinked]. Both are decided by the store's own
	// uniqueness inside the step, never by a read before it. Of two calls for
	// one identity, exactly one creates an account.
	Register(ctx context.Context, rec account.Record, issuer, subject string) (account.Record, error)
}

// OIDCRegistrarConfig configures an [OIDCRegistrar].
type OIDCRegistrarConfig struct {
	// Accounts is the site's adapter. Required.
	Accounts OIDCAccounts

	// AllowRegistration is the registration switch of the site, the same
	// function the site passes as [account.HandlerConfig.AllowSignup] for the
	// local signup, so that both ways in open and close together. Required,
	// and never nil: a site that always allows passes a function that returns
	// nil, a site that never allows passes one that returns an error. It runs
	// only for an identity that has no account yet, so a person who already
	// registered can sign in while registration is closed. It sees the
	// request of the callback. A returned error is wrapped in
	// [ErrRegistrationClosed] and reaches the log, so its text holds no value
	// of the request.
	AllowRegistration func(r *http.Request) error

	// Fields builds the account to create from the verified identity. It
	// runs after the email checks, so Email is set and verified, and it is
	// the place for the site's own rules about the address, for example a
	// list of allowed domains, which it enforces by returning an error. Nil
	// uses the verified address as the login, unchanged.
	//
	// The login of the record must be the verified address, the case of the
	// ASCII letters aside, which is what makes the store's uniqueness the
	// refusal of an address that an account holds already. The comparison
	// is [account.FoldLogin], and no other letter folds: an address with a
	// non ASCII letter that Unicode folds to an ASCII one is a different
	// address. A store that treats logins as case insensitive must use the
	// same function, and the hook may use it too. The ID, the password hash and the TOTP
	// secret it returns are dropped: an account created here has no password
	// and no second factor, and cannot sign in with one.
	Fields func(ctx context.Context, id oidc.Identity) (account.Record, error)
}

// OIDCRegistrar turns a verified [oidc.Identity] into a local account at the
// sign in callback: the account the identity is linked to, or a new one when
// the site allows it. Build it with [NewOIDCRegistrar].
type OIDCRegistrar struct {
	accounts OIDCAccounts
	allow    func(r *http.Request) error
	fields   func(ctx context.Context, id oidc.Identity) (account.Record, error)
}

// NewOIDCRegistrar validates cfg and returns an OIDCRegistrar.
func NewOIDCRegistrar(cfg OIDCRegistrarConfig) (*OIDCRegistrar, error) {
	switch {
	case cfg.Accounts == nil:
		return nil, errors.New("page: OIDCRegistrarConfig.Accounts is required")
	case cfg.AllowRegistration == nil:
		return nil, errors.New("page: OIDCRegistrarConfig.AllowRegistration is required")
	}

	return &OIDCRegistrar{accounts: cfg.Accounts, allow: cfg.AllowRegistration, fields: cfg.Fields}, nil
}

// Resolve returns the account an identity signs in as, and whether this call
// created it. The site calls it in its sign in callback after
// [oidc.Provider.Exchange], and starts the session of the returned
// [account.Identity].
//
// An identity that is linked to an account signs in as that account, whatever
// its email claim says now, and the registration switch is not asked. For an
// identity without an account Resolve checks, in this order: the registration
// switch ([ErrRegistrationClosed]), the email claim ([ErrEmailMissing],
// [ErrEmailUnverified]), the site's [OIDCRegistrarConfig.Fields] hook and
// [account.CheckLogin], and then creates the account and its link in one step.
// An address that an account holds already is refused with [ErrEmailTaken]. The
// identity is never linked to an existing account here: a link is added only
// by a signed in person, through [Handlers.OIDCLinkHandlers].
//
// Two first sign ins of one identity that run together create one account.
// The one that lost the race finds the account of the winner and signs in as
// it, with created false.
//
// Any other error is a failure of a store or of the hook. Nothing it returns
// holds an address, a subject or a token.
func (g *OIDCRegistrar) Resolve(r *http.Request, id oidc.Identity) (account.Identity, bool, error) {
	ctx := r.Context()

	if id.Subject == "" {
		return account.Identity{}, false, errLinkNoSubject
	}

	if id.Issuer == "" {
		return account.Identity{}, false, errLinkNoIssuer
	}

	found, err := g.accounts.AccountOf(ctx, id.Issuer, id.Subject)
	switch {
	case err == nil:
		return found, false, nil
	case !errors.Is(err, ErrNotFound):
		return account.Identity{}, false, typeCause("look up the linked account", err)
	}

	if err := g.allow(r); err != nil {
		return account.Identity{}, false, fmt.Errorf("%w: %w", ErrRegistrationClosed, err)
	}

	rec, err := g.record(ctx, id)
	if err != nil {
		return account.Identity{}, false, err
	}

	created, err := g.accounts.Register(ctx, rec, id.Issuer, id.Subject)
	switch {
	case err == nil:
		return account.Identity{ID: created.ID, Login: created.Login}, true, nil
	case errors.Is(err, account.ErrConflict), errors.Is(err, ErrIdentityLinked):
		// Another sign in of this identity may have created the account
		// between the lookup and the registration. Then this one is the same
		// person arriving twice, and it signs in as the account of the winner.
		found, lookup := g.accounts.AccountOf(ctx, id.Issuer, id.Subject)
		if lookup == nil {
			return found, false, nil
		}

		if !errors.Is(lookup, ErrNotFound) {
			return account.Identity{}, false, typeCause("look up the linked account", lookup)
		}

		if errors.Is(err, account.ErrConflict) {
			return account.Identity{}, false, fmt.Errorf("%w: %w", ErrEmailTaken, account.ErrConflict)
		}

		return account.Identity{}, false, ErrIdentityLinked
	default:
		return account.Identity{}, false, typeCause("register the account", err)
	}
}

// record checks the email claim and builds the account to create.
func (g *OIDCRegistrar) record(ctx context.Context, id oidc.Identity) (account.Record, error) {
	if id.Email == "" {
		return account.Record{}, ErrEmailMissing
	}

	if !id.EmailVerified {
		return account.Record{}, ErrEmailUnverified
	}

	rec := account.Record{Login: id.Email}
	if g.fields != nil {
		var err error

		rec, err = g.fields(ctx, id)
		if err != nil {
			return account.Record{}, typeCause("build the account fields", err)
		}
	}

	if err := account.CheckLogin(rec.Login); err != nil {
		return account.Record{}, err
	}

	if account.FoldLogin(rec.Login) != account.FoldLogin(id.Email) {
		return account.Record{}, errRegisterLogin
	}

	// An account created from an identity has no password and no second
	// factor, whatever the hook returned.
	return account.Record{Login: rec.Login}, nil
}

var errRegisterLogin = errors.New("page: the login of the new account is not the verified email address")
