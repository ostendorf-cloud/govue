# mcpauth

The guard in front of a product's MCP endpoint, extracted from calbridge. Rules for changing it.
"MCP endpoint guard" in `docs/concepts/govue.md` is the spec.

## Scope

- It holds tokens, the Origin check, the limits and the audit hook, and the anonymous mode for a
  product with no accounts, and nothing else.
- No MCP protocol, no tool, no rule body, no scope list. A product keeps those. The one look
  into a request is the body cap and the first byte: the guard buffers the body once under the
  product's cap and refuses a JSON-RPC array with 400, and never parses the JSON. A stream, a
  subscription and a batch inside one tool call stay in the product.
- No session, no cookie, no CSRF. A bearer token is never a cookie.
- A new exported name needs a reason in the pull request. The surface is `Config`, `Guard`,
  `New`, `Token`, `Scope`, `Store`, `Recorder`, `AuditEntry`, `Audit`, `FromContext`,
  `Refusal`, `RefusalReason` with `ReasonUnknown`, `ReasonRevoked`, `ReasonExpired` and
  `ReasonBlocked`, `ErrNotFound` and `ErrInvalid`, and for the anonymous mode `AnonymousConfig`,
  `Anonymous` and `NewAnonymous`.

## Constraints

- The standard library plus govue packages `api`, `clientip`, `ratelimit` and the internal
  `bearer` and `origin`. Nothing else.
- The origin rule is `internal/origin.Normalize`, shared with `language`. Never write a second
  one. A wildcard entry is refused in `New`, not in the shared rule, because TypeScript mirrors
  that rule in `web/src/i18n/legal.ts`.
- The store sees a hash, never the secret. The guard never logs a secret, a hash or a header.
- Every failed token check gives the same 401 bytes. A new refusal must not tell a revoked token
  from an unknown one, by body, header or timing of a lookup.
- The failure budget of the client address is peeked at before the token is read. An empty
  budget gives the 429 without a store lookup, whatever the request carries, and a valid token
  from that address waits for the refill. Owner decision of 2026-12-01, it replaces the one of
  2026-11-30. A blocked request spends nothing, so it never pushes the refill out.
- A failure spends one unit from the budget after the store lookup. The budget turns a 401 into
  a 429 and limits the noise and the lookups of an address that is already blocked. Never
  describe it as a limit on guesses. A valid token never spends from it. Take still answers 429
  when a concurrent request took the last unit between the peek and the spend.
- The Origin check runs before the budget is peeked at and spends nothing.
- The body is read once, under a cap the product sets with no default, and the handler gets the
  same bytes back. In token mode it is read after the token and the call budget, so a request
  with no valid token never makes the guard buffer anything. The array check looks at the first
  byte after white space and nothing more. Never add a JSON parse here.
- An error of `New` names the field and never quotes a value.
- `Config.OnRefusal` is called once for a token that was looked up and refused: unknown, revoked
  or expired, revoked first. It runs after the lookup, before the failure budget and before the
  refusal is written. It is also called once for every blocked request, with `ReasonBlocked`,
  before the 429 is written. No lookup ran for it. It never changes the answer: its error is
  logged, its panic is recovered and logged by type, and the answer equals the answer without a
  hook.
- The hook is synchronous, so its run time is part of the response time. Its work must not depend
  on the reason, in line with the timing rule above. Docs and examples show a bounded queue every
  reason passes through, never a filter on a reason inside the hook. The blocked path skips the
  lookup by design, so its response time is shorter. The rule means the same work in the hook for
  every reason, never equal run time of the whole request. Say so plainly, never claim equal
  time.
- A product must not write one audit row per blocked request. A blocked client can make the hook
  run once per request with any content. A product filters `ReasonBlocked` and `ReasonUnknown`,
  which have no token id, at the drain, outside the request.
- The hook never gets the secret or the hash. Its request is a copy without `Authorization`,
  `Proxy-Authorization` and the body, its context has a deadline and no cancellation, and
  `TokenID` is empty for an unknown and for a blocked request. Never add a field that carries
  either value, and never pass the original request.
- `Audit` returns the recorder's own error. The product rolls its change back on it. It refuses a
  nil recorder and, with `ErrInvalid`, a token with no ID or owner, and records nothing.

## Anonymous mode

- It has no token, no store, no audit and no identity. Never add one: a product with accounts
  uses `Guard`.
- The order is fixed and each step spends nothing the step before it refused: Origin, method
  (POST only, 405 with `Allow`), the budget of the client, the global budget, the body.
- The client budget comes before the global one. An address over its own limit must never drain
  the global budget. A test pins the order.
- Both budgets, the body cap, the call timeout and the proxy choice are required with no default.
  An error of `NewAnonymous` names the field and never quotes a value.
- The proxy choice is `TrustedProxies` or `Direct`, exactly one. The guard builds the resolver
  itself, so it can check the list: an empty list, an invalid prefix and a list whose union covers
  a whole address family are refused. A single `/0` does, and so do two `/1` that meet. The check
  is `clientip.CoversFamily`, a bit trie per family, the one copy of the rule that
  `clientip.ParseCIDRs` applies too. Never add a second copy here and never add an accessor to
  `clientip.Resolver` for this.
- `PerClient` and `Global` must be two limiters. One shared limiter mixes the client keys with the
  global key, so `NewAnonymous` refuses the same pointer for both.
- The budget key is `clientip.Key` of the resolved address. The global budget is one key.
- The call timeout is a context deadline on the request handed on. It is cooperative, so the
  server's write timeout stays the hard bound. Never wrap the handler in `http.TimeoutHandler`: it
  buffers the response and breaks a streaming one.
- A stream and a subscription are refused by the product, not here.
- The tool policy of an anonymous endpoint binds the product, because the guard never sees a tool.
  "What an anonymous endpoint may offer" in `docs/concepts/mcp-access.md` is the spec.
  - Read only tools by default. A tool that writes needs an ADR in the product naming it and its cost.
  - A tool never reads or changes the data of one owner.
  - A tool that destroys what it reads, sends mail or spends a shared quota is a write. The last
    two need a budget of their own.

## Tests

- No network, no socket. Fakes of `Store` and `Recorder` in the test file, a fixed clock.
- Every refusal goes through `Middleware` with `httptest`, not through an internal function.
- A test that pins one answer compares the bytes of the others against it.
