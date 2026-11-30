// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/ostendorf-cloud/govue/api"
)

// revokeResult is the body of the 200 of [Handlers.DeleteRevoke].
type revokeResult struct {
	SessionsEnded bool `json:"sessions_ended"`
}

// DeleteRevoke answers POST with the revocation of a queued deletion. The body
// holds the token of the deletion notice and nothing else. It needs no
// session, since the link is often opened on another device, and it keeps the
// origin check. It belongs outside the session bound token check of the site,
// behind the site's per client limit.
//
// The steps run in this order:
//
//  1. the method, the origin, a strict body and the hash of the token
//  2. [Store.ClearDeletion], which un-queues the account and returns its id
//  3. every session of the account ends
//  4. the 200 with sessions_ended, and no session is started
//
// Every unknown, used or late token answers 400 [CodeTokenInvalid]. A store
// failure in step 2 answers 500, and the token is intact, because step 2 is the
// one step that uses it: the same link works on a retry. A failure of step 3
// is logged by type and answers sessions_ended false. The revocation stands and
// cannot be retried, since the token is used. Without [Config.DeleteData] the
// handler answers 404.
func (h *Handlers) DeleteRevoke() http.Handler {
	if !h.deletion {
		return api.NotFoundHandler()
	}

	return h.route(http.MethodPost, h.serveDeleteRevoke)
}

func (h *Handlers) serveDeleteRevoke(w http.ResponseWriter, r *http.Request) error {
	var req confirmRequest
	if err := h.decode(r, &req); err != nil {
		return err
	}

	ctx := r.Context()

	accountID, err := h.store.ClearDeletion(ctx, hashDeleteToken(req.Token), h.now())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return tokenInvalid()
		}

		return api.Internal(fmt.Errorf("page: clear the deletion: %w", err))
	}

	// The one request window of the block. From ClearDeletion on, the account
	// is no longer queued, so the session lookup of the site stops refusing a
	// session that survived a failed step 7 of the deletion. That session works
	// again until EndSessions below ends it. The order cannot be turned:
	// ClearDeletion is the step that proves the token and yields the id.
	ended := h.endSessions(ctx, accountID, "revocation")

	w.Header().Set("Cache-Control", "no-store")

	return api.Write(w, http.StatusOK, revokeResult{SessionsEnded: ended})
}
