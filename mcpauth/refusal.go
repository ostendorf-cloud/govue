// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mcpauth

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// refusalTimeout is the deadline of the context a refusal hook receives. The
// guard waits for the hook, so the deadline bounds a hook that honours its
// context. A hook that ignores it holds the request for as long as it blocks.
const refusalTimeout = 2 * time.Second

// RefusalReason says why the guard refused a request that carried or could
// carry a token. The values are fixed, so an application may store or switch
// on them.
type RefusalReason string

const (
	// ReasonUnknown means the store holds no token with that hash.
	ReasonUnknown RefusalReason = "unknown"
	// ReasonRevoked means the token was found and its owner revoked it. A
	// token that is both revoked and expired is reported as revoked.
	ReasonRevoked RefusalReason = "revoked"
	// ReasonExpired means the token was found, is not revoked and has expired.
	ReasonExpired RefusalReason = "expired"
	// ReasonBlocked means the failed attempt budget of the client address was
	// empty, so the guard refused the request with a 429 before it read the
	// token and did not look anything up. The request may carry no token, a
	// malformed one or a valid one, and the guard does not know which.
	ReasonBlocked RefusalReason = "blocked"
)

// Refusal describes one refused token for Config.OnRefusal. It holds no
// secret and no hash, because the hook must not be able to write either into
// a log or a table.
type Refusal struct {
	// Reason is one of the Reason constants.
	Reason RefusalReason
	// TokenID is the id of the token the store found. It is empty for
	// ReasonUnknown and ReasonBlocked, because there is no token to name.
	TokenID string
}

// report hands a refused token to the hook, if one is set. It never changes
// the answer: an error of the hook is logged, a panic is recovered and logged
// by its type, and the caller writes the same refusal either way.
func (g *Guard) report(r *http.Request, f Refusal) {
	if g.onRefusal == nil {
		return
	}
	// The record is wanted even when the client has gone, so the hook does not
	// inherit the cancellation of the request, only its values and a deadline.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), refusalTimeout)
	defer cancel()
	defer func() {
		// The value of a panic can hold anything the hook touched, so the log
		// names its type only.
		if p := recover(); p != nil {
			g.logger.ErrorContext(ctx, "report a refused api token", "panic", fmt.Sprintf("%T", p))
		}
	}()
	if err := g.onRefusal(hookRequest(ctx, r), f); err != nil {
		g.logger.ErrorContext(ctx, "report a refused api token", "error", err)
	}
}

// hookRequest copies r for the hook without the credentials and without the
// body. The Authorization header of the request is the secret, so no copy
// may carry it. The original request is left as it is.
func hookRequest(ctx context.Context, r *http.Request) *http.Request {
	c := r.Clone(ctx)
	for name := range c.Header {
		if strings.EqualFold(name, "Authorization") || strings.EqualFold(name, "Proxy-Authorization") {
			delete(c.Header, name)
		}
	}
	c.Body = http.NoBody
	c.GetBody = nil
	return c
}
