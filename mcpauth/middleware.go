// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mcpauth

import (
	"context"
	"errors"
	"net/http"

	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/clientip"
	"github.com/ostendorf-cloud/govue/internal/bearer"
	"github.com/ostendorf-cloud/govue/internal/origin"
)

// tokenKey is the context key of the authenticated token.
type tokenKey struct{}

// FromContext returns the token Middleware authenticated for this request. It
// reports false on a request that did not pass through the middleware.
func FromContext(ctx context.Context) (Token, bool) {
	t, ok := ctx.Value(tokenKey{}).(Token)
	return t, ok
}

// Middleware returns next behind the guard. Every refusal is answered here in
// the error shape of the api package, and next runs only for a request with a
// listed or absent Origin, a usable token, which FromContext returns, and a
// body within Config.MaxBodyBytes that is not a JSON-RPC array.
//
// It belongs on the handler registered on the mux, like middleware.RateLimit,
// so the access log carries the route pattern.
func (g *Guard) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The Origin check comes first and spends nothing: a page in a
		// browser is refused before it can try a token.
		if !originAllowed(g.origins, r.Header) {
			api.WriteError(w, r, api.PermissionDenied("forbidden origin"))
			return
		}

		// An address with an empty failure budget is refused before the token
		// is read, so it costs no store lookup. Peek spends nothing: a blocked
		// request does not push the refill out, and a valid token from this
		// address waits for the budget like every other request.
		key := clientip.Key(g.clientIP.Resolve(r))
		if allowed, wait := g.failures.Peek(key); !allowed {
			g.report(r, Refusal{Reason: ReasonBlocked})
			api.WriteError(w, r, api.TooManyRequests(wait))
			return
		}

		token, ok := g.authenticate(r)
		if !ok {
			// A failure, a store error included, costs the client address.
			// Peek passed, but a concurrent request can take the last unit
			// before this one does, and then the 401 becomes a 429.
			if allowed, wait := g.failures.Take(key); !allowed {
				api.WriteError(w, r, api.TooManyRequests(wait))
				return
			}
			w.Header().Set("WWW-Authenticate", "Bearer")
			api.WriteError(w, r, api.Unauthenticated("unauthorized"))
			return
		}

		if g.calls != nil {
			if allowed, wait := g.calls.Take(token.ID); !allowed {
				api.WriteError(w, r, api.TooManyRequests(wait))
				return
			}
		}

		// The body is read last, for an authenticated request that has its
		// call budget: a client with no valid token never makes the guard
		// buffer anything. A refused batch or a body over the cap still costs
		// the call it counted.
		buffered, refusal := bufferBody(w, r, g.maxBody)
		if refusal != nil {
			api.WriteError(w, r, refusal)
			return
		}

		next.ServeHTTP(w, buffered.WithContext(context.WithValue(r.Context(), tokenKey{}, token)))
	})
}

// authenticate finds the usable token of a request. Every way to fail is the
// same false, so the caller cannot tell a missing header from a revoked
// token. A token that was looked up and refused goes to the refusal hook
// before authenticate returns, so before any refusal is written.
func (g *Guard) authenticate(r *http.Request) (Token, bool) {
	kind, value := bearer.Classify(r.Header)
	if kind != bearer.Bearer {
		return Token{}, false
	}
	h, ok := g.parse(value)
	if !ok {
		return Token{}, false
	}

	token, err := g.store.FindByHash(r.Context(), h)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			g.logger.ErrorContext(r.Context(), "look up an api token", "error", err)
			return Token{}, false
		}
		g.report(r, Refusal{Reason: ReasonUnknown})
		return Token{}, false
	}
	// A token with no id or no owner is a bug of the adapter. It is refused,
	// because the id keys the budget and the audit row.
	if token.ID == "" || token.Owner == "" {
		g.logger.ErrorContext(r.Context(), "look up an api token", "error", "the store returned a token without id or owner")
		return Token{}, false
	}
	if token.Usable(g.now()) {
		return token, true
	}
	// Revoked wins over expired: the owner's act is the more telling fact.
	reason := ReasonExpired
	if token.RevokedAt != nil {
		reason = ReasonRevoked
	}
	g.report(r, Refusal{Reason: reason, TokenID: token.ID})
	return Token{}, false
}

// originAllowed applies the Origin rule, for both modes. A request with no Origin header is
// allowed: an MCP client is not a browser and sends none. A request that
// carries one is allowed only when every value is on the list, so a page in
// a browser cannot reach the endpoint unless the operator named it. The value
// "null" and anything that is not an origin are never on the list.
func originAllowed(origins map[string]struct{}, h http.Header) bool {
	for _, value := range h.Values("Origin") {
		got, err := origin.Normalize(value)
		if err != nil {
			return false
		}
		if _, ok := origins[got]; !ok {
			return false
		}
	}
	return true
}
