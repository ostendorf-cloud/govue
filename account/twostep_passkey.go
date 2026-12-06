// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account

import (
	"context"
	"fmt"
	"net/http"
)

// HoldPendingLogin starts a second step that runs outside this package, the
// passkey second step of the passkey package. It reads the pending login from
// its cookie, checks it as [Handlers.LoginTOTP] does, and puts it back
// unchanged, with the same attempts and the same expiry, under a fresh token.
// It sets the cookie to that token, so a ceremony the person cancels can
// begin again.
//
// It returns the id of the pending account and ref, the store key of the
// fresh token. The caller keeps ref on the server, never sends it to the
// browser, and hands it to [Handlers.FinishPendingLogin]. ref is a hash of
// the token, so a dump of the caller's store yields no usable cookie.
//
// A missing cookie and a pending login that cannot go on answer
// [ErrInvalidCredentials], unwrapped. A store failure answers its error,
// wrapped. Every refusal but a missing cookie clears the cookie.
//
// It checks neither method nor origin and peeks no budget of
// [HandlerConfig.AccountLimiter]: the caller is a handler that checks both
// itself, and a failed passkey second step costs no budget of
// [SecondFactorKey], see the ADR on the two step login.
func (h *Handlers) HoldPendingLogin(w http.ResponseWriter, r *http.Request) (accountID, ref string, err error) {
	cookie, err := r.Cookie(h.pendingName)
	if err != nil || cookie.Value == "" {
		return "", "", ErrInvalidCredentials
	}

	held, err := h.service.holdPending(r.Context(), cookie.Value)
	if err != nil {
		h.clearPending(w)

		return "", "", err
	}
	h.setPending(w, held.token, held.expiresAt)

	return held.accountID, held.key, nil
}

// FinishPendingLogin finishes a second step that began with
// [Handlers.HoldPendingLogin]. It takes the pending login behind ref, checks
// again that it is unexpired, has attempts left and is bound to the account
// and the password hash the store holds now, and calls verify with the
// account. verify runs the second factor, the passkey assertion, and answers
// whether it passed.
//
// When verify passes, it clears the cookie and returns the account for the
// caller to start a session with. The pending login is used up.
//
// When verify does not pass, the attempt counts like a wrong TOTP code: the
// record goes back under a fresh token with one attempt fewer and the
// original expiry, the cookie is set to that token, and the answer is
// [ErrInvalidCredentials]. With no attempt left the login ends and the cookie
// is cleared.
//
// A ref that names no pending login that can go on answers
// [ErrInvalidCredentials], unwrapped, and clears the cookie. An error of
// verify or of a store is a failure, not a refusal: it ends the pending
// login, clears the cookie and answers the error, wrapped.
//
// Like HoldPendingLogin it checks neither method nor origin and touches no
// budget of [HandlerConfig.AccountLimiter].
func (h *Handlers) FinishPendingLogin(w http.ResponseWriter, r *http.Request, ref string,
	verify func(ctx context.Context, id Identity) (bool, error),
) (Identity, error) {
	ctx := r.Context()

	p, rec, err := h.service.takePendingKey(ctx, ref)
	if err != nil {
		h.clearPending(w)

		return Identity{}, err
	}

	id := Identity{ID: rec.ID, Login: rec.Login}
	passed, err := verify(ctx, id)
	if err != nil {
		h.clearPending(w)

		return Identity{}, fmt.Errorf("account: verify the second factor: %w", err)
	}
	if !passed {
		step, err := h.service.wrongSecondStep(ctx, p)
		if step.Pending != "" {
			h.setPending(w, step.Pending, step.ExpiresAt)
		} else {
			h.clearPending(w)
		}

		return Identity{}, err
	}

	h.clearPending(w)

	return id, nil
}
