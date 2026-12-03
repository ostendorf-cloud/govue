// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mcpauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"time"

	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/clientip"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// globalKey is the one key of the global budget. Every request spends from it,
// so it holds one bucket whatever the client.
const globalKey = "global"

// AnonymousConfig configures NewAnonymous.
type AnonymousConfig struct {
	// PerClient is the budget of one client, keyed by clientip.Key of the
	// resolved address: an IPv4 address or an IPv6 /64. Every request spends
	// one unit, and an empty budget gives 429 with Retry-After. Required. The
	// product builds it, so it chooses the burst, the period and the number of
	// keys, and nothing here has a default.
	//
	// The limiter evicts an arbitrary bucket when it is full, so a flood of
	// distinct keys can reset the budget of a heavy address. The budgets are per
	// process: several replicas multiply them.
	PerClient *ratelimit.Limiter
	// Global is one budget over every client, so many addresses together cannot
	// use up a resource the product shares. A request spends from it after
	// PerClient, so an address over its own limit never drains it. One busy
	// client that PerClient lets through can still empty it and starve the
	// others. Required, and a different limiter than PerClient.
	Global *ratelimit.Limiter
	// MaxBodyBytes is the largest request body the guard passes on, with no
	// default: a longer one gets 413. A body that opens with "[" gets 400. See
	// Config.MaxBodyBytes. Required, and positive.
	MaxBodyBytes int64
	// CallTimeout is the deadline of one call: the request handed to the next
	// handler carries a context that ends this long after the guard let it
	// through. A slow call holds a resource the call budget does not count.
	// The deadline is only as good as the handler: one that ignores its context
	// runs on, so the server's write timeout stays the hard bound. Required,
	// and positive.
	CallTimeout time.Duration
	// TrustedProxies lists the proxies whose X-Forwarded-For the guard trusts,
	// as for clientip.NewResolver. A product behind a reverse proxy sets it,
	// otherwise the guard sees the proxy and every client shares one key. A
	// list that is too wide lets a client pick its own key, so the guard refuses
	// one whose prefixes together cover every IPv4 or every IPv6 address, a
	// single /0 or for example 0.0.0.0/1 with 128.0.0.0/1. Exactly one of
	// TrustedProxies and Direct is required.
	TrustedProxies []netip.Prefix
	// Direct says the product faces its clients with no proxy in front, so the
	// TCP peer is the client. It is an explicit flag because a guard that
	// trusts no proxy behind one gives every client the same key, and that
	// mistake must be a decision and not a missing line.
	Direct bool
	// Origins lists the browser origins that may call the endpoint, with the
	// rules of Config.Origins. Empty means no browser origin is allowed. A
	// request with no Origin header passes.
	Origins []string
}

// Anonymous guards an MCP endpoint that takes no token, for a product with no
// accounts. It has no identity, no revocation and no audit: what it offers is
// the Origin rule, two budgets and the body rules. It is safe for concurrent
// use.
type Anonymous struct {
	perClient *ratelimit.Limiter
	global    *ratelimit.Limiter
	maxBody   int64
	timeout   time.Duration
	clientIP  *clientip.Resolver
	origins   map[string]struct{}
}

// NewAnonymous validates cfg and returns the guard. An error names the field
// and never quotes its value.
func NewAnonymous(cfg AnonymousConfig) (*Anonymous, error) {
	switch {
	case cfg.PerClient == nil:
		return nil, errors.New("mcpauth: PerClient is required, an anonymous guard with no client budget is not offered")
	case cfg.Global == nil:
		return nil, errors.New("mcpauth: Global is required, an anonymous guard with no global budget is not offered")
	case cfg.MaxBodyBytes < 1:
		return nil, errors.New("mcpauth: MaxBodyBytes is required and must be positive, a guard with no body cap is not offered")
	case cfg.CallTimeout <= 0:
		return nil, errors.New("mcpauth: CallTimeout is required and must be positive")
	case len(cfg.TrustedProxies) == 0 && !cfg.Direct:
		return nil, errors.New("mcpauth: TrustedProxies or Direct is required, " +
			"a guard behind a proxy that trusts none gives every client one key")
	case len(cfg.TrustedProxies) > 0 && cfg.Direct:
		return nil, errors.New("mcpauth: TrustedProxies and Direct exclude each other")
	case cfg.PerClient == cfg.Global:
		return nil, errors.New("mcpauth: PerClient and Global must be two limiters, one shared limiter mixes the client keys with the global key")
	}
	for i, p := range cfg.TrustedProxies {
		switch {
		case !p.IsValid():
			return nil, fmt.Errorf("mcpauth: TrustedProxies[%d] is not a prefix", i)
		case p.Bits() == 0:
			return nil, fmt.Errorf("mcpauth: TrustedProxies[%d] covers every address", i)
		}
	}
	// No single prefix is wide enough, but several can add up to a whole family.
	if clientip.CoversFamily(cfg.TrustedProxies, true) {
		return nil, errors.New("mcpauth: TrustedProxies together cover every IPv4 address")
	}
	if clientip.CoversFamily(cfg.TrustedProxies, false) {
		return nil, errors.New("mcpauth: TrustedProxies together cover every IPv6 address")
	}

	origins, err := parseOrigins(cfg.Origins)
	if err != nil {
		return nil, err
	}
	return &Anonymous{
		perClient: cfg.PerClient,
		global:    cfg.Global,
		maxBody:   cfg.MaxBodyBytes,
		timeout:   cfg.CallTimeout,
		clientIP:  clientip.NewResolver(cfg.TrustedProxies),
		origins:   origins,
	}, nil
}

// Middleware returns next behind the guard. Every refusal is answered here in
// the error shape of the api package, in this order, and each step spends
// nothing the step before it refused:
//
//  1. An Origin header that is not on the list gets 403. No Origin passes.
//  2. Any method but POST gets 405, so the endpoint opens no stream.
//  3. An empty budget of the client gets 429 with Retry-After.
//  4. An empty global budget gets 429 with Retry-After.
//  5. A body over MaxBodyBytes gets 413 and a JSON-RPC array gets 400. The
//     body is read once, only now, and next reads the same bytes.
//
// next runs with a context that ends CallTimeout after this point. A refusal
// of a stream or a subscription needs the MCP protocol and stays in next.
//
// It belongs on the handler registered on the mux, like middleware.RateLimit,
// so the access log carries the route pattern.
func (a *Anonymous) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !originAllowed(a.origins, r.Header) {
			api.WriteError(w, r, api.PermissionDenied("forbidden origin"))
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			api.WriteError(w, r, api.New(http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed"))
			return
		}

		// The client budget comes first: Take always spends, and with the
		// global budget first one address over its own limit would still drain
		// it.
		if allowed, wait := a.perClient.Take(clientip.Key(a.clientIP.Resolve(r))); !allowed {
			api.WriteError(w, r, api.TooManyRequests(wait))
			return
		}
		if allowed, wait := a.global.Take(globalKey); !allowed {
			api.WriteError(w, r, api.TooManyRequests(wait))
			return
		}

		buffered, refusal := bufferBody(w, r, a.maxBody)
		if refusal != nil {
			api.WriteError(w, r, refusal)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), a.timeout)
		defer cancel()
		next.ServeHTTP(w, buffered.WithContext(ctx))
	})
}
