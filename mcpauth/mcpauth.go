// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

// Package mcpauth holds the guard in front of an MCP server endpoint, the
// part every product repeats: API tokens, the Origin check, the limits and
// the audit hook. It carries no protocol, no tool and no rule of a product.
// The product keeps its tools, its scopes and its store.
//
// A token is minted by Guard.Mint as the prefix and 256 random bits in
// base64url. Only its SHA-256 hash is stored, so a database read gives no
// working token. The hash is enough to look a token up because the secret is
// random and long, not a password a person chose, and a slow hash would only
// cost time on every request. The secret is shown once, to the person who
// minted it.
//
// Guard.Middleware answers a request in this order, and each step spends
// nothing the step before it refused:
//
//  1. A request with an Origin header that is not on the list gets 403. A
//     request with no Origin header is not from a browser page and passes.
//  2. A client address whose failure budget is empty gets 429 before the
//     token is read. The guard peeks at the budget, spends nothing and looks
//     nothing up, so a blocked address costs no store lookup. A valid token
//     from it is refused too, until the budget refills. Config.OnRefusal sees
//     the request with ReasonBlocked and cannot change the answer.
//  3. A request with no usable token gets one 401. A missing header, a second
//     Authorization header, a malformed secret, an unknown, a revoked and an
//     expired token are the same bytes. Every such failure spends one unit
//     from the budget of the client address, after the store lookup, and a
//     valid token spends none. Config.OnRefusal sees an unknown, a revoked and
//     an expired token between the lookup and the spend, and cannot change
//     the answer. The budget limits the noise and the lookups of one address
//     once it is empty. It is no limit on guesses: the 256 bit secret is what
//     protects a token.
//  4. A valid token spends from its own call budget, if one is set, and an
//     empty budget gives 429. Nothing else is limited here.
//  5. The guard buffers the body once under Config.MaxBodyBytes. A longer body
//     gets 413. A body whose first byte after white space is "[" is a
//     JSON-RPC batch and gets 400, because one counted request would run every
//     message in it. The guard never parses the JSON, and the handler reads
//     the same bytes. Only a request that passed the steps before is read.
//
// The handler behind it reads the token with FromContext, checks its scope
// with Guard.Allows and records a change with Audit. A scope that falls short
// is not a 401: the token is fine and the product says what it may not do.
//
// A refused token is recorded through Config.OnRefusal. The hook gets a
// Refusal with the reason (ReasonUnknown, ReasonRevoked, ReasonExpired or
// ReasonBlocked) and the token id when the store found the token, and a copy
// of the request without its Authorization header and body. It never gets the
// secret or its hash. The guard calls it synchronously, once per refused
// token and once per blocked request, so it must be fast and must do the same
// work for every reason, because its run time is part of the response time.
// A blocked request skips the lookup by design, so the guard itself takes a
// different time for it, and the same work in the hook is all the rule asks
// for. Its error is logged and its panic is recovered, and neither changes
// the answer, which is the same 401 for every token reason and the same 429
// as any other empty budget gives. The product stores the record, and never
// one row per blocked request: it filters ReasonBlocked and ReasonUnknown,
// which have no token id, when it drains its queue. A missing header, a
// malformed secret and a store error are not refused tokens and are not
// reported, unless the address was blocked.
//
// The package imports no session, no CSRF protector and no cookie. A bearer
// token is never a cookie, so the CSRF check has nothing to do on this
// endpoint.
//
// Beyond the protocol, the guard looks at the first byte of the body and
// nothing else. A request that opens a stream, a subscription and a batch
// inside one tool call need the MCP protocol and stay in the product.
//
// A product with no accounts uses Anonymous instead of Guard. NewAnonymous
// takes no store and reads no token. Its middleware applies the Origin rule,
// allows POST only, spends one unit from the budget of the client and one from
// a global budget, buffers the body under the same cap and refuses a batch the
// same way, then gives the handler a deadline per call. The product builds
// both budgets, sets the cap and the deadline, and says either which proxies it
// trusts for X-Forwarded-For or that it faces its clients directly. None of
// them has a default, and NewAnonymous refuses a config that leaves one out.
package mcpauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/ostendorf-cloud/govue/clientip"
	"github.com/ostendorf-cloud/govue/internal/origin"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// secretBytes is the random part of a secret, in bytes.
const secretBytes = 32

// maxPrefix bounds a prefix, so the secret stays one short line.
const maxPrefix = 16

// ErrNotFound is what a Store returns when no token matches. A lookup that
// fails any other way is an infrastructure fault and is logged.
var ErrNotFound = errors.New("mcpauth: token not found")

// ErrInvalid is a call the guard refuses: a Mint with no owner, no scope or no
// lifetime, and an audit hook of a token with no id or no owner.
var ErrInvalid = errors.New("mcpauth: invalid token request")

// Scope is what a token may do. The names belong to the product, such as
// "read" and "write". The guard compares them through Config.Covers and
// holds no list of its own.
type Scope string

// Token is a bearer credential a client uses to act as one account. It never
// holds the secret or the hash: the secret is shown once at the mint and the
// hash is written once and read only by the lookup.
type Token struct {
	// ID is the product's id of the token, never empty once stored. The audit
	// row and the per token budget use it.
	ID string
	// Owner is the account the token acts as. It is the key a product uses
	// for a budget per account.
	Owner string
	// Name is the label its owner gave it.
	Name  string
	Scope Scope
	// ExpiresAt is required. A token that never expires is a credential
	// nobody remembers to revoke.
	ExpiresAt time.Time
	// RevokedAt is nil until the owner revokes the token. A revoked token
	// stays as a row, so the audit log keeps something to point at.
	RevokedAt *time.Time
	CreatedAt time.Time
}

// Usable reports whether the token authenticates a request at the given
// time: not revoked and not yet expired.
func (t Token) Usable(at time.Time) bool {
	return t.RevokedAt == nil && at.Before(t.ExpiresAt)
}

// Store is the product's table of tokens. The guard calls three methods and
// the product keeps everything else, such as the list a person sees, the
// limit of live tokens and the scope of an account (a row level security
// scope, a tenant) inside its own adapter.
//
// No method returns a hash, and the secret never reaches a Store.
type Store interface {
	// Create stores t with the hash of its secret and returns the stored
	// token, with the ID and the CreatedAt the product assigns.
	Create(ctx context.Context, t Token, hash []byte) (Token, error)
	// FindByHash is the one lookup that runs before any account is known,
	// because a request carries a token and no account. It returns the row
	// whatever its state and ErrNotFound when no token has that hash. The
	// guard decides with Token.Usable.
	//
	// Any other error answers 401 like a failed check, spends from the
	// failure budget and is logged unchanged, so an adapter error must not
	// carry the hash.
	FindByHash(ctx context.Context, hash []byte) (Token, error)
	// Revoke sets the revocation time once. A token that is already revoked,
	// and one the caller may not touch, both report ErrNotFound.
	Revoke(ctx context.Context, id string, at time.Time) error
}

// Config configures New.
type Config struct {
	// Store is required.
	Store Store
	// Logger is required. A lookup that fails other than with ErrNotFound is
	// logged by its error, never with a token or a hash.
	Logger *slog.Logger
	// Prefix starts every secret, such as "cbt_". It lets a person and a
	// secret scanner recognise one. It is 1 to 16 letters, digits and
	// underscores.
	Prefix string
	// FailedAttempts is the failure budget per client address. The guard
	// peeks at it before it reads the token: an address with an empty budget
	// gets a 429 without a store lookup, and a valid token from it is refused
	// until the budget refills. A failed token check spends one unit after
	// the store lookup. A valid token spends nothing. It does not limit
	// guesses, the 256 bit secret is what protects a token. Required.
	FailedAttempts *ratelimit.Limiter
	// ClientIP resolves the address FailedAttempts keys on. Nil trusts no
	// proxy, so a product behind a reverse proxy must set it, otherwise
	// every client shares one failure budget.
	ClientIP *clientip.Resolver
	// Calls limits the requests of one token, keyed by Token.ID. Nil sets no
	// limit. A limit per account or per tool is the product's own use of
	// ratelimit.
	Calls *ratelimit.Limiter
	// MaxBodyBytes is the largest request body the guard passes on, set by the
	// product with no default. After the token and the call budget have passed,
	// the guard reads the body once under this cap: a longer one gets 413 and a
	// body that opens with "[" (a JSON-RPC batch, which would run many calls
	// for one counted request) gets 400. It looks at the first byte only and
	// never parses the JSON. The handler behind the guard reads the same bytes.
	// Required, and positive.
	MaxBodyBytes int64
	// Origins lists the browser origins that may call the endpoint, each as
	// scheme://host[:port]. The match is exact and ignores case. Empty means
	// no browser origin is allowed. An entry with a path, a wildcard,
	// credentials or a value that is not an origin is refused.
	Origins []string
	// Covers reports whether a token of scope held may do what needs scope
	// need. Nil means the scopes must be equal. A product where write
	// includes read passes its own rule.
	Covers func(held, need Scope) bool
	// OnRefusal is called once for every token the guard refuses after the
	// store lookup: unknown, revoked and expired. It is also called once for
	// every request from an address with an empty failure budget, with
	// ReasonBlocked and no token id, because the guard answers it before it
	// reads the token. Nil sets no hook and the guard behaves as without one.
	// A request with no usable header, a secret of the wrong shape, a store
	// error and a row without id or owner are not reported, unless the
	// address was blocked, because no token was found or judged.
	//
	// For a looked up token the hook runs after the lookup, before the failed
	// attempt budget is spent and before the refusal is written. For a blocked
	// request it runs before the 429 is written and no lookup has happened.
	// A client can make it run once per request with an unknown secret, and
	// a blocked client once per request with any content, so a product never
	// writes a row per call. It bounds that itself and filters ReasonBlocked
	// and ReasonUnknown, which have no token id, when the queue is drained.
	//
	// The hook runs inside the request, so its run time is part of the
	// response time. Its work must not depend on the reason: do the same work
	// for every reason, for example hand the Refusal to a bounded queue that
	// every reason passes through and write the rows from a worker. The guard
	// skips the lookup for a blocked request by design, so the whole response
	// time of a blocked request is shorter than that of a looked up token.
	// The same work in the hook is what the rule asks for, not equal run time.
	// A product that switches on the reason gets the value ReasonBlocked.
	// A product that wants fewer rows for ReasonUnknown filters them later,
	// outside the request, for example when the queue is drained.
	//
	// The request is a copy without the Authorization and Proxy-Authorization
	// headers and without a body, and the hook must treat it as read only. Its
	// context carries the values of the request, a deadline of two seconds
	// and no cancellation, so a record is written when the client has gone.
	// The hook never receives the secret or its hash.
	//
	// The guard calls the hook synchronously, so the client waits for it. It
	// must be fast and must honour its context: one that ignores the context
	// holds the request for as long as it blocks. An error is logged and a
	// panic is recovered and logged by its type. Neither changes the answer,
	// which is the same bytes for every reason.
	OnRefusal func(r *http.Request, f Refusal) error
	// Now is the clock tokens are checked and minted against. Nil is
	// time.Now.
	Now func() time.Time
}

// Guard authenticates the requests of an MCP endpoint and mints and revokes
// its tokens. It is safe for concurrent use.
type Guard struct {
	store     Store
	logger    *slog.Logger
	prefix    string
	failures  *ratelimit.Limiter
	clientIP  *clientip.Resolver
	calls     *ratelimit.Limiter
	maxBody   int64
	origins   map[string]struct{}
	covers    func(held, need Scope) bool
	onRefusal func(r *http.Request, f Refusal) error
	now       func() time.Time
}

// New validates cfg and returns the guard. An error names the field and
// never quotes its value.
func New(cfg Config) (*Guard, error) {
	switch {
	case cfg.Store == nil:
		return nil, errors.New("mcpauth: Store is required")
	case cfg.Logger == nil:
		return nil, errors.New("mcpauth: Logger is required")
	case cfg.FailedAttempts == nil:
		return nil, errors.New("mcpauth: FailedAttempts is required, a guard with no failure budget is not offered")
	case !validPrefix(cfg.Prefix):
		return nil, errors.New("mcpauth: Prefix must be 1 to 16 letters, digits and underscores")
	case cfg.MaxBodyBytes < 1:
		return nil, errors.New("mcpauth: MaxBodyBytes is required and must be positive, a guard with no body cap is not offered")
	}

	origins, err := parseOrigins(cfg.Origins)
	if err != nil {
		return nil, err
	}

	g := &Guard{
		store:     cfg.Store,
		logger:    cfg.Logger,
		prefix:    cfg.Prefix,
		failures:  cfg.FailedAttempts,
		clientIP:  cfg.ClientIP,
		calls:     cfg.Calls,
		maxBody:   cfg.MaxBodyBytes,
		origins:   origins,
		covers:    cfg.Covers,
		onRefusal: cfg.OnRefusal,
		now:       cfg.Now,
	}
	if g.clientIP == nil {
		g.clientIP = clientip.NewResolver(nil)
	}
	if g.covers == nil {
		g.covers = func(held, need Scope) bool { return held == need }
	}
	if g.now == nil {
		g.now = time.Now
	}
	return g, nil
}

// parseOrigins normalises the list of browser origins. Both modes share it, so
// the rule stays one. An error names the entry and never quotes it.
func parseOrigins(list []string) (map[string]struct{}, error) {
	origins := make(map[string]struct{}, len(list))
	for i, raw := range list {
		if strings.Contains(raw, "*") {
			return nil, fmt.Errorf("mcpauth: Origins[%d] must not hold a wildcard", i)
		}
		got, err := origin.Normalize(raw)
		if err != nil {
			return nil, fmt.Errorf("mcpauth: Origins[%d]: %w", i, err)
		}
		origins[got] = struct{}{}
	}
	return origins, nil
}

func validPrefix(p string) bool {
	if p == "" || len(p) > maxPrefix {
		return false
	}
	for i := range len(p) {
		c := p[i]
		letter := 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
		if !letter && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

// Mint creates a token and returns its secret, which the caller shows once
// and never stores, and the stored token. It sets ExpiresAt from lifetime,
// which must be positive, and ignores any ID, CreatedAt and RevokedAt of t.
// Owner and Scope are required. Which scopes exist, how long a lifetime may
// be and how many live tokens an account holds are the product's checks, made
// before the call.
func (g *Guard) Mint(ctx context.Context, t Token, lifetime time.Duration) (string, Token, error) {
	if t.Owner == "" || t.Scope == "" || lifetime <= 0 {
		return "", Token{}, fmt.Errorf("mcpauth: mint: %w", ErrInvalid)
	}

	raw := make([]byte, secretBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", Token{}, fmt.Errorf("mcpauth: read random bytes: %w", err)
	}
	secret := g.prefix + base64.RawURLEncoding.EncodeToString(raw)

	t.ID, t.CreatedAt, t.RevokedAt = "", time.Time{}, nil
	t.ExpiresAt = g.now().Add(lifetime).UTC()

	stored, err := g.store.Create(ctx, t, hash(secret))
	if err != nil {
		return "", Token{}, fmt.Errorf("mcpauth: store the token: %w", err)
	}
	return secret, stored, nil
}

// Revoke revokes the token with this id at the guard's clock. The error wraps
// ErrNotFound when there is no such token, or it is already revoked, or the
// store holds it for another account.
func (g *Guard) Revoke(ctx context.Context, id string) error {
	if err := g.store.Revoke(ctx, id, g.now().UTC()); err != nil {
		return fmt.Errorf("mcpauth: revoke the token: %w", err)
	}
	return nil
}

// Allows reports whether t may do what needs scope need. An empty need is a
// bug of the caller and is never allowed.
func (g *Guard) Allows(t Token, need Scope) bool {
	return need != "" && g.covers(t.Scope, need)
}

// hash is the SHA-256 of a secret.
func hash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// parse reports whether value is shaped like a secret of this guard and
// returns its hash. A value of any other shape cannot be a secret, so the
// caller refuses it without a lookup. The check reads nothing the store
// holds, so it says nothing about whether a token exists.
func (g *Guard) parse(value string) ([]byte, bool) {
	want := len(g.prefix) + base64.RawURLEncoding.EncodedLen(secretBytes)
	if len(value) != want || !strings.HasPrefix(value, g.prefix) {
		return nil, false
	}
	if _, err := base64.RawURLEncoding.DecodeString(value[len(g.prefix):]); err != nil {
		return nil, false
	}
	return hash(value), true
}
