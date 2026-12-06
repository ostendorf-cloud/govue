---
status: accepted
date: 2026-12-06
---

# Two step login and recovery codes

## Context and Problem Statement

- `account.Service.Login` checks the password and the TOTP code in one call. There is no state
  between two requests.
- A passkey as the second factor needs a WebAuthn ceremony after the password check, so the
  login spans at least two requests.
- Between those requests the server must hold a half authenticated state. It is no session, and
  it must not be usable as one.
- An account that loses its TOTP device and every passkey is locked out. Only an operator can
  let the person back in.
- `account.Store` and `passkey.Store` are public contracts. A new method breaks every adapter of
  every consumer.
- The Argon2id hasher has one slot by default, so every derivation on a login path is a queue.
- A product may run several replicas behind one load balancer.

## Decision Drivers

- A password alone never yields a session, unless the product opts in.
- The half authenticated state is short lived, single use and bound to the password it proved.
- A guess of a second factor costs as much budget as a guess of a password.
- Recovery needs no operator and leaves a trace the account owner can see.
- Additive: the one shot login, its handler and both store interfaces stay as they are.
- Standard library only, and `account` keeps not importing `session` or `passkey`.

## Considered Options

- Pending state: a server side store with an atomic `Take`, or a signed stateless token.
- Recovery code hash: SHA-256 over a domain string, or Argon2id.
- Recovery code storage: an optional `account.RecoveryStore`, or new methods on `account.Store`.

## Decision Outcome

Chosen option: a server side pending store, recovery codes hashed with SHA-256, and an optional
`account.RecoveryStore`. The store makes the pending state single use and revocable. The codes
carry enough entropy for a fast hash. The optional interface keeps every existing adapter intact.

### Pending state

- `account.PendingStore` has `Put` and an atomic `Take`. The default is a bounded in memory
  store that evicts the oldest record when full, like `MemoryChallengeStore`.
- The password step writes a record and sets the cookie `__Host-govue-login-pending`: Secure,
  HttpOnly, `SameSite=Strict`, `Path=/`, no domain.
- With `AllowPlainHTTP` the cookie is `govue-login-pending` without Secure, as the passkey
  challenge cookie does it.
- The cookie is cleared on success and whenever the pending login ends.
- The cookie value is 32 random bytes. The store keys the record by their SHA-256, so a store
  dump yields no usable cookie.
- The record holds the account id, the login, a fingerprint of the password hash, the attempts
  left and the expiry. The fingerprint is HMAC-SHA-256 of the hash under the fixed public key
  `govue/account/pending-hash/v1`. The key is a domain separator, not a secret.
- `account.Store` has only `FindByLogin`. A second step reads the account by the login of the
  record and refuses it when the id differs from the record's account id.
- The bound hash is the one the store holds when the password step ends. After a successful
  rehash that is the new hash, so the owner's own second step passes.
- A record lives five minutes and allows at most five attempts.
- A second step takes the record. A wrong code puts back a record under a fresh id, with one
  attempt fewer and the original expiry, and sets the new cookie. A replayed old cookie finds
  nothing.
- An empty or unparsable code costs an attempt like a wrong one.
- The step refuses a record whose password hash no longer matches the stored one. A password
  change between the two steps ends the pending login.
- The password step answers a wrong password and an unknown login the same way. A right
  password without a usable second factor and without `AllowPasswordOnly` is told apart by
  design.

### Second steps

- TOTP: `LoginTOTP` takes the pending record and a code, and consumes the code through
  `AdvanceTOTPCounter` as today.
- Recovery: `LoginRecovery` takes the pending record and one recovery code.
- Neither runs an Argon2id derivation, so neither waits for the hasher slot.
- Passkey: `passkey.Handlers.SecondFactorBegin` and `SecondFactorFinish` run a ceremony for the
  account of the pending record.
- Begin takes the pending record and puts it back under a fresh id with the same attempts and
  the same expiry. It stores that id in the passkey challenge, under the existing cookie
  `__Host-govue-passkey`.
- Finish takes the challenge and then the pending record. It checks the hash binding, the
  attempts and the expiry again.
- Finish refuses a credential that does not belong to the pending account, as `LoginFinish`
  does.
- The passkey second step has a ceremony value of its own. A discoverable or a registration
  challenge never completes a pending login, and the old finish handlers refuse the new value.
- `passkey.Config.SecondStep` is an optional interface, and `account.Handlers` implements it.
  `passkey` reaches the pending state only through it.
- User verification stays required. The passwordless passkey login is unchanged.

### Recovery codes

- A set is ten codes. Each code is 10 bytes from `crypto/rand`, 80 bits.
- A read error of `crypto/rand` fails the generation and never falls back.
- The code is the RFC 4648 base32 encoding of the 10 bytes: exactly 16 characters, with no
  padding and no modulo bias. It is shown in groups of four.
- Input longer than 64 bytes is refused before any other work on the code. It runs after the
  pending login is taken and costs an attempt like any other wrong code.
- Normalisation is closed: ASCII letters become upper case, and only `-` and space are dropped.
- Any other character and any length other than 16 after normalisation refuse the code.
- The stored hash is SHA-256 over `govue/account/recovery-code/v1`, a zero byte, the length of
  the account id as four bytes big endian, the account id and the 16 character code.
- `account.RecoveryStore` has `ReplaceRecoveryCodes`, `UseRecoveryCode` and
  `RecoveryCodesLeft`. `ServiceConfig.Recovery` sets it, and without it there is no recovery
  route.
- `UseRecoveryCode` is a conditional delete of the matching hash. Two racing uses of one code
  succeed once.
- A new set through `ReplaceRecoveryCodes` needs a session, `VerifyPassword` and the
  `WrongPasswordKey` budget, so a stolen session alone cannot replace the owner's codes.
- `account.Store` and `passkey.Store` gain no method.

### Using a recovery code

- The service consumes the code first, then ends every session of the account through
  `EndSessions`, then starts the new session.
- When `EndSessions` fails, the answer is a 5xx with no new session. The code stays consumed,
  and the failure is logged at Warn.
- A use logs at Warn with the account id and the codes left, never the code.
- An optional `OnRecoveryCodeUsed` callback lets the product tell the owner.
- The answer carries `recovery_codes_left`, so the form can ask for a new set.

### Rate limits

- The existing per client limiter stands in front of every new route.
- The pending record carries its own attempt budget of five.
- `SecondFactorKey(id)`, with the domain `govue/account/second-factor/v1`, is the per account
  budget in `HandlerConfig.AccountLimiter`.
- The handler peeks that budget first and takes from it only on a wrong code. A recovery code
  shares the budget of the TOTP code.
- A peek that refuses does not consume the pending record.
- A failed passkey second step neither peeks nor takes `SecondFactorKey`. A forged assertion is
  not guessable, and a shared budget would let a password holder lock out the owner's passkey.
  The five attempts of the record and the per client limiter bound it. Owner decision of 2026-12-06.

### API

- `Service.Login` and the one shot login handler stay unchanged.
- New service calls: `LoginPassword`, `LoginTOTP` and `LoginRecovery`. `PasswordStep` is the
  result of the password step.
- `ServiceConfig.HasPasskey` is a callback that tells whether the account holds a passkey. An
  error answers 5xx and is never read as "no passkey".
- `ServiceConfig.AllowPasswordOnly` is an opt in, off by default. Without it, an account with no
  second factor gets no session from the password step.
- An account with an unconfirmed TOTP secret counts as one without a second factor. Its password
  step yields a session only with `AllowPasswordOnly`.
- `PasswordStep.TOTP` is true only with a `TOTPCounter` above zero and a non-empty secret. An
  account with a counter and no secret could never pass `LoginTOTP`, so it counts as one
  without TOTP. It gets the password only path when the product opts in, and
  `ErrNoSecondFactor` otherwise.

### Failure handling in the second step

- A store failure in a second step ends the login. The record is not put back, and the person
  starts again with the password.
- A failed put back of the record logs at Warn with the account id and answers
  `ErrInvalidCredentials` with no token. The answer looks like an ended login.
- The service checks expiry and attempts again after `Take`. A store that misses them, as the
  contract requires it not to, still cannot hand out a stale record.

### Scope

- The two step login is for the cookie client only.
- A bearer client and a native app keep the one shot issue of `devicehttp`.
- A recovery path for a bearer client is a follow up issue.

### Consequences

- Good: a passkey can stand behind the password, and TOTP and passkey offer the same login shape.
- Good: a locked out owner signs in with a code, without an operator, and every other session
  ends.
- Good: a recovery check costs one SHA-256 and never waits for the hasher slot.
- Good: every existing adapter and consumer keeps working, because every change is additive.
- Bad: a product with several replicas needs a shared `PendingStore` with an atomic `Take`. The
  in memory default holds the record on one replica only.
- Bad: the in memory account limiter counts per replica, so several replicas multiply the
  second factor budget.
- Bad: a second cookie exists during a login, and the product's privacy text must name it.
- Bad: a leaked set of recovery codes bypasses the second factor. Only regeneration or use
  removes them.
- Bad: the passkey ceremony gains a third kind, and the handlers must keep the three apart.
- Bad: the bounded memory store evicts the oldest record. An attacker with an account of their
  own can push out a victim's pending record. The per client limiter bounds that.
- Bad: peek and take share no lock. Parallel pending records can overshoot the per account
  budget by their number, which the per client limiter bounds.
- Bad: whoever knows the password can exhaust the second factor budget. TOTP and recovery are
  then blocked for the owner until it refills, as the login ceiling already accepts.

### Confirmation

- A reviewer for security boundaries signs this ADR off before the first code pull request of
  #384 merges. Status moves to `accepted` then.
- The conformance suites of `accounttest` and `passkeytest` pin the store rules above.
- A test pins that no discoverable and no registration challenge completes a pending login.
- A test pins that an assertion of another account's passkey never completes a pending login.

## Pros and Cons of the Options

### Server side pending store

- Good: single use through the atomic `Take`, so a replayed cookie finds nothing.
- Good: the attempt count lives on the server and cannot be reset by the client.
- Bad: a product with several replicas needs a shared store.

### Signed stateless token

- Good: no store and no shared state across replicas.
- Bad: not single use. A replay inside the lifetime gets fresh attempts, unless a deny list
  holds every used token, which is a store again.
- Bad: a signing key to manage and rotate.
- Rejected for the reason `session` and ADR 0001 already rejected a signed credential.

### SHA-256 over a domain string

- Good: 80 random bits resist a brute force of a dump without a slow hash.
- Good: one hash per attempt, and the hasher slot stays free for passwords.
- Bad: a weak code generator would make the hash weak too, so the generator is `crypto/rand` only.

### Argon2id per code

- Good: the same hash as the password.
- Bad: a check derives against up to ten codes, or one per attempt in the single hasher slot.
  Every recovery attempt then blocks password logins.
- Rejected: the entropy of the code already does what the slow hash would.

### New methods on `account.Store`

- Good: one interface for the adapter to implement.
- Bad: a breaking change for every adapter, including products that never offer recovery.
- Rejected: `account.Store` carries only the calls its own login logic needs.

## More Information

### Related

- ADR 0001, the device token sessions, keeps the one shot issue for native apps.
- Concept doc: `docs/concepts/govue.md`, sections "Local accounts" and "Passkeys".
- Issue #384, and the owner decisions of 2026-12-06 on it.
