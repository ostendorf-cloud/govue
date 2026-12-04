// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/internal/bearer"
)

const (
	// CodeLastSignInMethod is the code of the refusal to unlink the last way an
	// account can sign in. It is the one answer of [Handlers.OIDCUnlink] that a
	// client may tell from the others, and only a signed in caller who has just
	// proved the password reaches it.
	CodeLastSignInMethod = "last_sign_in_method"

	messageUnlinkBearer = "a device token cannot unlink an identity"
	messageLastMethod   = "the identity is the last way to sign in to the account"
	messageNoIdentity   = "the identity is not linked to the account"
	messageIdentityID   = "id is required"

	// maxIdentityID bounds the handle a client sends. A site's handle is short,
	// so a longer value is refused before any derivation.
	maxIdentityID = 128
)

// ErrLastMethod is what [OIDCIdentities.Unlink] answers when the removal would
// leave the account with neither a password hash nor a linked identity.
var ErrLastMethod = errors.New("page: the identity is the last sign in method of the account")

// OIDCChange says what happened to the identities of an account, for
// [OIDCConfig.Changed].
type OIDCChange string

const (
	// OIDCLinked is an identity that was linked, by the link finish.
	OIDCLinked OIDCChange = "linked"

	// OIDCUnlinked is an identity that was unlinked, by [Handlers.OIDCUnlink].
	OIDCUnlinked OIDCChange = "unlinked"
)

// OIDCIdentity is one linked identity of an account, as the site stores it.
type OIDCIdentity struct {
	// ID is the handle of the link: opaque, unique across the site and never
	// reused for another link. It must not be, hold or be derivable from the
	// subject, since it goes to the client and comes back to name the identity
	// to unlink. It is no secret: an account can only unlink what it holds.
	ID string

	// Issuer is the issuer of the provider that vouched for the identity. The
	// page maps it to a provider name and never sends it on.
	Issuer string
}

// OIDCIdentities is the optional part of the OIDC link that lists the
// identities of an account and unlinks one. It is a separate interface so
// that a site whose [OIDCLinks] predates it keeps compiling. A site turns it
// on with [OIDCConfig.Identities].
//
// Every method must be safe for concurrent use. No error text may carry an
// issuer, a subject or a login: the page logs the type of an error only, and
// never sends any part of it.
type OIDCIdentities interface {
	// Identities returns the identities the account holds, in a stable order.
	// An account without any returns an empty list and no error.
	Identities(ctx context.Context, accountID string) ([]OIDCIdentity, error)

	// Unlink removes the identity with the handle id from the account. It
	// answers [ErrNotFound] for a handle that is unknown or that another
	// account holds, with no difference between the two, and [ErrLastMethod]
	// when the account has no password hash and this is its only identity.
	//
	// The check of the last method and the removal must be one atomic step, for
	// example one transaction that locks the account row: two requests that
	// unlink the two identities of an account without a password must never
	// both succeed. A site that keeps the password hash in another store reads
	// it inside that step. The page cannot do this check, since it would read
	// the password and the links at different times.
	Unlink(ctx context.Context, accountID, id string) error
}

// unlinkRequest is the body of [Handlers.OIDCUnlink].
type unlinkRequest struct {
	ID              string `json:"id"`
	CurrentPassword string `json:"current_password"`
}

// OIDCUnlink answers POST with the removal of one linked identity. The body
// holds id, the handle from the identity list of [Handlers.Info], and
// current_password. It answers 204. The steps run in this order and stop at the
// first that refuses:
//
//  1. the method and the origin
//  2. a bearer client, 403, whatever its token is worth
//  3. a strict body, then the session, 401 without one
//  4. the id, 400 when it is empty or longer than a handle can be
//  5. a peek of the wrong password budget, 429 over budget
//  6. the password, where a wrong one spends a token of that budget and
//     answers 403 invalid_credentials
//  7. [OIDCIdentities.Unlink], 404 for a handle the account does not hold and
//     409 [CodeLastSignInMethod] for the last method
//  8. [OIDCConfig.Changed] with [OIDCUnlinked], after the removal stands
//
// An unlink always needs the current password, so an account without a
// password hash cannot unlink: it gets the 403 of a wrong password, which
// spends a token of the budget like one. Signing in again through the
// provider as the proof is not covered. A site that wants it needs a second
// proof route of its own.
//
// Without [OIDCConfig.Identities] the handler answers 404. A site that mounts
// it must keep it behind the session and CSRF chain of its other password
// checking routes.
func (h *Handlers) OIDCUnlink() http.Handler {
	if h.link == nil || h.link.identities == nil {
		return api.NotFoundHandler()
	}

	return h.route(http.MethodPost, h.serveOIDCUnlink)
}

func (h *Handlers) serveOIDCUnlink(w http.ResponseWriter, r *http.Request) error {
	if kind, _ := bearer.Classify(r.Header); kind != bearer.None {
		return api.PermissionDenied(messageUnlinkBearer)
	}

	var req unlinkRequest
	if err := h.decode(r, &req); err != nil {
		return err
	}

	id, ok, err := h.current(r)
	if err != nil {
		return api.Unavailable("session store is unavailable").WithCause(err)
	}

	if !ok {
		return api.Unauthenticated("log in first")
	}

	if req.ID == "" || len(req.ID) > maxIdentityID {
		return api.Invalid(messageIdentityID)
	}

	ctx := r.Context()

	if err := h.checkPassword(ctx, id, req.CurrentPassword); err != nil {
		return err
	}

	if err := h.link.identities.Unlink(ctx, id.ID, req.ID); err != nil {
		switch {
		case errors.Is(err, ErrNotFound):
			return api.NotFound(messageNoIdentity)
		case errors.Is(err, ErrLastMethod):
			return api.New(http.StatusConflict, CodeLastSignInMethod, messageLastMethod)
		default:
			return api.Internal(fmt.Errorf("page: unlink the identity: %w", err))
		}
	}

	h.notifyOIDC(ctx, id.ID, OIDCUnlinked)

	api.NoContent(w)

	return nil
}

// notifyOIDC runs [OIDCConfig.Changed] after a link or an unlink stands. The
// callback gets the account id and what happened, never an issuer, a subject
// or a label. It runs under its own deadline and survives the cancellation of
// the request, a panic is recovered and a failure is logged by type only, so
// the change it reports stands either way.
func (h *Handlers) notifyOIDC(ctx context.Context, accountID string, change OIDCChange) {
	if h.link == nil || h.link.changed == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callbackTimeout)
	defer cancel()

	var err error

	cause := guard("oidc changed callback", func() { err = h.link.changed(ctx, accountID, change) })
	if cause == nil && err != nil {
		cause = typeCause("oidc changed callback", err)
	}

	if cause != nil {
		h.log(ctx).ErrorContext(ctx, "page: identity change stands, the changed callback failed",
			"change", string(change), "error", cause.Error())
	}
}

// identityInfo is one identity in the answer of [Handlers.Info].
type identityInfo struct {
	ID       string `json:"id"`
	Provider string `json:"provider,omitempty"`
	Label    string `json:"label,omitempty"`
}

// identityList builds the identities the page shows. The provider is found by
// the issuer, and an identity of an issuer the set no longer holds shows with
// no name: the page then says "linked identity". No subject and no issuer
// leaves the server.
func (l *linkState) identityList(list []OIDCIdentity) []identityInfo {
	out := make([]identityInfo, 0, len(list))

	for _, item := range list {
		info := identityInfo{ID: item.ID}

		for _, name := range l.set.Names() {
			if p, ok := l.set.Provider(name); ok && p.Issuer() == item.Issuer {
				info.Provider = name
				info.Label = l.set.Label(name)

				break
			}
		}

		out = append(out, info)
	}

	return out
}

// identitiesOf reads the identities of the account for [Handlers.Info].
func (h *Handlers) identitiesOf(ctx context.Context, id account.Identity) ([]identityInfo, error) {
	list, err := h.link.identities.Identities(ctx, id.ID)
	if err != nil {
		return nil, fmt.Errorf("page: list the linked identities: %w", err)
	}

	return h.link.identityList(list), nil
}
