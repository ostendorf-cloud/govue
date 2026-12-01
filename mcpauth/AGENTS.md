# mcpauth

The guard in front of a product's MCP endpoint, extracted from calbridge. Rules for changing it.
"MCP endpoint guard" in `docs/concepts/govue.md` is the spec.

## Scope

- It holds tokens, the Origin check, the limits and the audit hook, and nothing else.
- No MCP protocol, no tool, no rule body, no scope list. A product keeps those.
- No session, no cookie, no CSRF. A bearer token is never a cookie.
- A new exported name needs a reason in the pull request. The surface is `Config`, `Guard`,
  `New`, `Token`, `Scope`, `Store`, `Recorder`, `AuditEntry`, `Audit`, `FromContext`,
  `Refusal`, `RefusalReason` with `ReasonUnknown`, `ReasonRevoked` and `ReasonExpired`,
  `ErrNotFound` and `ErrInvalid`.

## Constraints

- The standard library plus govue packages `api`, `clientip`, `ratelimit` and the internal
  `bearer` and `origin`. Nothing else.
- The origin rule is `internal/origin.Normalize`, shared with `language`. Never write a second
  one. A wildcard entry is refused in `New`, not in the shared rule, because TypeScript mirrors
  that rule in `web/src/i18n/legal.ts`.
- The store sees a hash, never the secret. The guard never logs a secret, a hash or a header.
- Every failed token check gives the same 401 bytes. A new refusal must not tell a revoked token
  from an unknown one, by body, header or timing of a lookup.
- A failure spends from the client address budget after the store lookup. The budget turns a 401
  into a 429 and limits the noise: an empty budget still costs a lookup and a correct secret
  still passes. Never describe it as a limit on guesses. A valid token never spends from it.
- The Origin check runs before the token is read and spends nothing.
- An error of `New` names the field and never quotes a value.
- `Config.OnRefusal` is called once for a token that was looked up and refused: unknown, revoked
  or expired, revoked first. It runs after the lookup, before the failure budget and before the
  refusal is written. It never changes the answer: its error is logged, its panic is recovered
  and logged by type, and the answer equals the answer without a hook.
- The hook is synchronous, so its run time is part of the response time. Its work must not depend
  on the reason, in line with the timing rule above. Docs and examples show a bounded queue every
  reason passes through, never a filter on a reason inside the hook.
- The hook never gets the secret or the hash. Its request is a copy without `Authorization`,
  `Proxy-Authorization` and the body, its context has a deadline and no cancellation, and
  `TokenID` is empty for an unknown token. Never add a field that carries either value, and
  never pass the original request.
- `Audit` returns the recorder's own error. The product rolls its change back on it. It refuses a
  nil recorder and, with `ErrInvalid`, a token with no ID or owner, and records nothing.

## Tests

- No network, no socket. Fakes of `Store` and `Recorder` in the test file, a fixed clock.
- Every refusal goes through `Middleware` with `httptest`, not through an internal function.
- A test that pins one answer compares the bytes of the others against it.
