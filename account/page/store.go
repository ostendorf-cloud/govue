// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"errors"
	"time"
)

// TokenHash is SHA-256 over a domain separator and the token. Never the token.
// Each kind of token has a domain separator of its own, so a token of one kind
// cannot stand in for another.
type TokenHash [32]byte

// ErrNotFound is what [Store] and [PendingStore] answer for an unknown, used
// or expired hash. The package has its own, as account and passkey each have
// theirs. An adapter maps its own not found error to this one.
var ErrNotFound = errors.New("page: not found")

// ErrConflict is what [Store.SetLogin] answers when the compare fails: the
// login changed meanwhile, the new login is taken or the account is queued.
// The handler answers token_invalid for it and 500 for every other error.
var ErrConflict = errors.New("page: conflict")

// ErrSessionsNotEnded is what the deletion and its revocation wrap when the
// change stands and ending the sessions of the account failed. The text is
// neutral, since the queue of a deletion and its revocation both use it. The
// cause is the callback's error, which goes to the log and never to the client.
var ErrSessionsNotEnded = errors.New("page: the change stands, ending the sessions failed")

// Store is what the account page needs from the site's user store, next to
// [account.Store]. The six methods serve the mail change and the deletion.
// The interface is one: a site with a mail change and no deletion implements
// the four deletion methods too, and they may return an error that is never
// called. Every method must be safe for concurrent use, and an error text must
// not carry a login or a token, because the handlers log by type only.
type Store interface {
	// LoginTaken reports whether any account holds the login, the caller's own
	// included, since it takes no id. The mail change handler answers the case
	// of the caller's own login before it calls this.
	LoginTaken(ctx context.Context, login string) (bool, error)

	// SetLogin is a compare and set. It answers [ErrConflict] for an oldLogin
	// that changed, a taken newLogin and a queued account. Any other error is a
	// store failure.
	SetLogin(ctx context.Context, id, oldLogin, newLogin string) error

	// QueueDeletion marks the account, stores the hash and the due time in one
	// step. A repeat changes nothing and returns queued false with the stored
	// due time.
	QueueDeletion(ctx context.Context, id string, hash TokenHash, due time.Time) (
		queued bool, stored time.Time, err error)

	// ClearDeletion undoes the queue of the account that holds the hash,
	// before its due time, and returns the id of that account. [ErrNotFound]
	// when the hash is unknown, used or late.
	ClearDeletion(ctx context.Context, hash TokenHash, now time.Time) (accountID string, err error)

	// ClaimDeletions returns the ids due at now and hides them until now plus
	// lease.
	ClaimDeletions(ctx context.Context, now time.Time, limit int, lease time.Duration) (
		ids []string, err error)

	// DeleteAccount removes or anonymises a claimed account with its rows.
	DeleteAccount(ctx context.Context, id string, now time.Time) error
}

// Change is the one pending mail change of an account. The record holds the
// mail change and nothing else, so it carries no kind.
type Change struct {
	AccountID, OldLogin, NewLogin string
	Expires                       time.Time
}

// PendingStore keeps the pending mail change by the hash of its token. It
// holds the mail change token only: the revoke token of a deletion lives in
// [Store], so a restart or a second replica cannot lose it. [MemoryStore] is
// the shipped one and is per process.
type PendingStore interface {
	// Put stores the record and replaces an earlier one of the same account.
	// It must not fail for capacity reasons unless the bound is the same for
	// every address: only a free address reaches Put, so a refusal tells a free
	// address from a taken or own one, which answer 202 after a Drop.
	Put(ctx context.Context, hash TokenHash, c Change) error

	// Take deletes and returns the record in one step. [ErrNotFound] when
	// unknown or expired.
	Take(ctx context.Context, hash TokenHash, now time.Time) (Change, error)

	// Drop removes the pending record of the account, if any.
	Drop(ctx context.Context, accountID string) error
}

// OIDCLinks is what the OIDC link needs from the site: which account holds an
// identity. The identity is the pair of issuer and subject, never a mail
// address.
type OIDCLinks interface {
	// Linked reports whether the account has a linked identity.
	Linked(ctx context.Context, id string) (bool, error)

	// Link adds the identity. It reports false when another account holds it.
	// Linking the same identity to the same account again reports true.
	Link(ctx context.Context, id, issuer, subject string) (linked bool, err error)
}
