// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/mail"
)

const (
	// deleteTokenDomain separates the hash of a revoke token from every other
	// token of this package, so a token of one kind cannot stand in for
	// another. The mail change token has a domain of its own.
	deleteTokenDomain = "govue/account/page/delete-revoke/v1\x00"

	messageDeleteRefused = "the account cannot be deleted"
)

// deleteRequest is the body of [Handlers.Delete].
type deleteRequest struct {
	CurrentPassword string `json:"current_password"`
}

// deleteResult is the body of the 200 of [Handlers.Delete].
type deleteResult struct {
	// Due is when the account is removed, unless the person revokes first.
	Due time.Time `json:"due"`

	// SessionsEnded is false when the deletion is queued but ending the
	// sessions failed. The site refuses every session of a queued account
	// either way.
	SessionsEnded bool `json:"sessions_ended"`
}

// hashDeleteToken is the hash a revoke token is stored under. Only this value
// is ever stored or looked up, never the token.
func hashDeleteToken(token string) TokenHash {
	return hashWithDomain(deleteTokenDomain, token)
}

// newDeleteToken returns a fresh revoke token and its hash.
func newDeleteToken() (token string, hash TokenHash, err error) {
	token, err = drawToken()
	if err != nil {
		return "", TokenHash{}, err
	}

	return token, hashDeleteToken(token), nil
}

// Delete answers POST with the queueing of an account deletion. The body holds
// current_password. It answers 200 with the due time and sessions_ended. The steps run in this
// order, and every one is safe to interrupt:
//
//  1. the method, the origin, a strict body and the session
//  2. a peek of the wrong password budget, 429 over budget
//  3. the password, where a wrong one spends a token of that budget and
//     answers 403 invalid_credentials
//  4. [Config.AllowDelete], after the password, so a refusal tells nothing to
//     a stranger
//  5. the revoke token and [Store.QueueDeletion], which stores the hash, the
//     queue state and the due time in one call, 500 on a failure
//  6. the pending mail change of the account is dropped, a failure is logged
//     and ignored
//  7. every session of the account ends, a failure is logged and answers
//     sessions_ended false
//  8. the 200
//  9. the notice with the revoke link, only when step 5 queued the account
//
// A repeat cannot reach step 3: the session lookup of the site refuses a
// queued account, so it answers 401, sends no mail and spends nothing of the
// wrong password budget. Only a race of two concurrent requests answers twice,
// with the first due time and one mail. The notice goes to the login of the
// session, after the answer, and [Handlers.Wait] waits for it. Without
// [Config.DeleteData] the handler answers 404.
func (h *Handlers) Delete() http.Handler {
	if !h.deletion {
		return api.NotFoundHandler()
	}

	return h.route(http.MethodPost, h.serveDelete)
}

func (h *Handlers) serveDelete(w http.ResponseWriter, r *http.Request) error {
	var req deleteRequest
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

	ctx := r.Context()

	if err := h.checkPassword(ctx, id, req.CurrentPassword); err != nil {
		return err
	}

	if h.allowDelete != nil {
		if err := h.allowDelete(r, id.ID); err != nil {
			var apiErr *api.Error
			if errors.As(err, &apiErr) {
				// The outer error may say more than the answer does.
				h.log(ctx).DebugContext(ctx, "page: deletion refused", "error", typeCause("allow delete", err).Error())

				return apiErr
			}

			return api.PermissionDenied(messageDeleteRefused).WithCause(err)
		}
	}

	token, hash, err := newDeleteToken()
	if err != nil {
		return api.Internal(err)
	}

	queued, due, err := h.store.QueueDeletion(ctx, id.ID, hash, h.now().Add(h.grace))
	if err != nil {
		return api.Internal(fmt.Errorf("page: queue the deletion: %w", err))
	}

	if h.pending != nil {
		if err := h.pending.Drop(ctx, id.ID); err != nil {
			h.log(ctx).ErrorContext(ctx, "page: deletion queued, dropping the pending change failed",
				"error", typeCause("drop", err).Error())
		}
	}

	ended := h.endSessions(ctx, id.ID, "deletion")

	answered := api.Write(w, http.StatusOK, deleteResult{Due: due.UTC(), SessionsEnded: ended})

	// Only the request that stored the token has a link to send. A repeat that
	// lost a race holds a token nobody stored.
	if queued {
		link := h.revokeURL + "?token=" + token
		h.mailLater(r, "deletion notice", id.Login, func() mail.Message { return h.texts.Deletion(id.Login, link, due) })
	}

	return answered
}

// endSessions ends every session of the account and reports whether it did.
// A failure is logged by type, wrapped in [ErrSessionsNotEnded], and the change
// it follows stands: what is the caller's to answer is sessions_ended false.
func (h *Handlers) endSessions(ctx context.Context, accountID, what string) bool {
	err := h.accounts.EndSessions(ctx, accountID)
	if err == nil {
		return true
	}

	cause := fmt.Errorf("%w: %w", ErrSessionsNotEnded, typeCause("end sessions", err))
	h.log(ctx).ErrorContext(ctx, "page: "+what+" stands, ending the sessions failed", "error", cause.Error())

	return false
}
