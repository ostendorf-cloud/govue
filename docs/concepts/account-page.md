# Account page

The design of the account page building block, issue 301. The owner answered every open
question on 2026-11-29. The concept is accepted before any code is written.

## Problem

- Every site with local users needs a page where a signed in user sees the login, changes the
  password, changes the mail address, links an OIDC identity and deletes the account.
- govue has the password change route (`account.Handlers.ChangePassword`) but no Vue form for it.
- govue has no mail change and no way to link an identity to a signed in account.
- govue has no way to delete an account. Each site builds the password check and the ending of
  the sessions on its own.
- wishlist built the link flow itself (`internal/auth/oidc.go`) and waits for this block in
  its issue 100. The next site with local users would build all of it again.
- The website rule forbids that: nothing govue provides is built in a site. Two copies of a
  password check or a mail confirmation drift apart, and that is where the bugs are.

## Goals

- One Vue view shows the login and four controls: password change, mail change, OIDC link and
  account deletion.
- Each control is visible only when the site enables it, and the server decides.
- The Go side is a set of routes over interfaces the site implements. govue owns no schema.
- Every change carries CSRF protection, except the confirmation of a new mail address and the
  revocation of a deletion, which have no session to bind a token to.
- A wrong current password has one answer, whatever the account.
- The password check and the mail change request are rate limited per account.
- A mail change takes effect only after the new address confirmed it, and the token in the mail
  is the whole proof, with no session.
- A confirmed mail change sends a notice mail to the old address.
- A deletion needs the current password and ends every session of the account.
- A deletion is queued, with a notice mail, and runs after a grace period of 7 days by default.
  The person can revoke it through the mail until then.
- The site can refuse a deletion through `AllowDelete` and removes its own data through
  `DeleteData`.
- One function, `RunDeletions`, removes the due accounts. It is idempotent, safe when two runs
  overlap and exits when nothing is due. An external cron calls it, and govue runs no job.
- Tests pin the visible and the hidden state of every control, in light and dark mode, in
  German and English.
- The module README documents the block and carries an example.
- wishlist drops its own link code for the block in a follow-up pull request.

## Non goals

- Deleting the site's own data. The site removes it in `DeleteData`, and govue never reaches it.
- Unlinking an OIDC identity.
- Registration and login pages. `GovueSignupForm` and `GovueLoginForm` stay as they are.
- Passkey management and TOTP re-enrolment. The view leaves a slot for them.
- A TOTP code for the mail change or the deletion. Not in this round.
- Any mail text. The site writes every word, as with `optin`.
- A new store schema. The site keeps its tables.

## Approach

### What govue has today

- `account`: `Service.ChangePassword`, `Handlers.ChangePassword`, `Store` with six methods,
  `Identity{ID, Login}`. A wrong current password is 403 `invalid_credentials`. A change ends
  every session, the caller's too, through `ServiceConfig.EndSessions`.
- `account.Store` has no method that changes a login or deletes an account. It is pinned by
  tests on purpose.
- `account.Service` has no password only check. `Login` and `ConfirmTOTP` need a code.
- `oidc`: `Provider.AuthCodeURL`, `NewLogin`, `Handlers.Callback` with a `StartSession`
  callback. It has no link mode. wishlist tells a link from a sign in by a marker in `Login.Next`.
- `mail`: `Sender`, `Message`, `MailboxKey`. `optin` is the pattern for a confirmation token,
  a memory store, a goroutine that sends after the answer and no enumeration.
- `ratelimit.Limiter` has `Take` and `Peek`. `csrf.Protector` is session bound middleware.
- Vue: `GovueCard`, `GovueField`, `GovueInput`, `GovueButton`, `GovueConfirmDialog`, `useForm`,
  `createClient` with `csrfToken`, `isBearerClient`, `localizeError` and the `govue.account`
  catalogue keys.
- govue has no route that reports the signed in login or which features a site enabled.

### Go side: a sub package `account/page`

- A sub package, like `session/devicehttp`, so `account` keeps its imports (`api`, `logging`)
  and stays free of mail and tokens, as `session` stays free of `api`.
- Routes, all JSON, mounted by the site under its account prefix:

| Route | Does |
| --- | --- |
| `GET info` | Answers `login`, `password`, `email`, `delete` and `oidc: {enabled, linked}` |
| `POST password` | The existing `account.Handlers.ChangePassword`, unchanged |
| `POST email` | Starts a mail change, always 202 |
| `POST email/confirm` | Takes the token from the mail link, changes the login, needs no session |
| `POST oidc/link` | Answers `{"redirect": provider url}` for a signed in account |
| `POST delete` | Queues the deletion of the signed in account after the current password |
| `POST delete/revoke` | Takes the token from the deletion notice, cancels it, needs no session |

- The finish of a link is the site's OIDC callback, an `oidc.Handlers` value whose
  `StartSession` links the identity instead of starting a session. wishlist does this today.
  The callback tells a link from a sign in by an additive field of `oidc.Login`, see below.
- The site implements:
  - `account.Store` as now, for the user store.
  - `page.Store`, six methods: `LoginTaken(ctx, login)`,
    `SetLogin(ctx, id, oldLogin, newLogin)`, a compare and set like `SetPasswordHash`, and
    the four deletion methods in "Account deletion".
  - `page.PendingStore`, three methods: `Put`, `Take` and `Drop(ctx, accountID)`, with a
    `MemoryStore` shipped. No SQL store, as with `optin`: the package doc has the schema.
  - `mail.Sender` and four text functions: the confirmation mail, the mail to a taken address,
    the change notice to the old address and the deletion notice with the revoke link.
  - For deletion: `DeleteData(ctx, accountID) error`, the site's removal of its own data.
  - `CurrentIdentity`, the callback `account.HandlerConfig` already takes.
  - For OIDC: a `*oidc.Provider`, an `oidc.LoginStore` (`*session.Codec` fits) and
    `OIDCLinks` with `Linked(ctx, id)` and `Link(ctx, id, subject)`.
- Normalising a login stays the site's: `Config.Normalize` runs before every lookup and write.
- A control is enabled by its interface being set. No `PendingStore` or `Sender` means no mail
  change, no `OIDCLinks` means no link control, no deletion notice text or no `DeleteData`
  means no deletion.
  `info` reports what is mounted.
- New in `account`: `Service.VerifyPassword(ctx, id, password)`. One Argon2id derivation, the
  same work for an unknown account, and `ErrInvalidCredentials` for every refusal.
  `ErrHashingBusy` and a store failure stay their own errors. The mail change and the deletion
  need it.

### Mail change

- The mail address is a login identity: `Record.Login` is the address, so a new address is a
  new login. wishlist does it, and a site whose login is no address leaves the mail control off.
- `POST email` takes `current_password` and `new_email`. The order: method, origin, strict body,
  session, account limit, password check, address check, global ceiling, token, answer.
- It answers 202 with an equal body for a free address, a taken one, the current one and a
  refused resend. A taken address gets the mail to a taken address instead of the confirmation.
  The mail is sent after the answer, in a goroutine, so SMTP time never shows.
- The wrong password answers 403 `invalid_credentials`, the same code and body as the password
  change.
- No TOTP code in this round. It matches the password change, which asks for the password only.
- Token: 32 random bytes from `crypto/rand`, base64url in the link query. Only SHA-256 over a
  domain separator and the token is stored, with the account id, the old and the new login.
- Single use: `Take` deletes and returns in one step. It expires after one hour: the person is
  at the page, and `optin`'s 48 hours is for a mail that may wait in a queue. One pending
  change per account: a new request replaces the old one, so only the newest link works.
- Bound to the account and the new address: `Take(ctx, hash, now)` returns the record, and
  `SetLogin` writes the account id and the new login of that record, never a value of the
  request. The confirm request carries the token and nothing else.
- The confirm route needs no session: the token in the mail is enough, also when the link
  opens in another browser. The mail is often read on another device than the page.
- Confirm is a POST from the page, never a GET of the link, so a mail scanner does not confirm.
  Every unknown, expired or used token answers one code, `token_invalid`.
- A confirmation never logs the visitor in. It starts no session, sets no cookie and calls no
  `StartSession`. It answers an empty 200.
- `SetLogin` compares the old login. A login that changed meanwhile or a new address taken in
  between answers `token_invalid` too.
- After the change the site's `Changed(ctx, accountID, newLogin)` callback refreshes the data
  of the sessions it holds. It gets no request and no response writer, so it cannot start a
  session. A mail change ends no session.
- The old address gets a change notice after every confirmed change. It is not optional: a
  missing text function is a config error. The mail holds:
  - no token
  - no link that changes anything, no undo and no confirm link
  - what changed, the login of the account, and when
- The notice is sent after the answer, in a goroutine, like the confirmation. A send failure is
  logged by type and does not undo the change.
- Mail bombing: the per account limit on requests, a per mailbox limit through
  `mail.MailboxKey`, and a global hourly ceiling that is never refunded, as in `contact` and
  `optin`.

### Security of the confirmation without a session

- The token in the mail proves the mailbox and nothing else. No password, no session and no
  CSRF token joins it, so the token must be:
  - single use, `Take` deletes it
  - bound to the account and to the new address, by its record
  - valid for one hour
  - stored hashed, never in clear
  - unable to log anyone in, the confirmation starts no session
- The route sits outside the session bound `csrf.Protector`, since a request without a session
  has no token to check. It keeps the origin check inside the handler. A forged cross site POST
  needs the token, which it cannot know.
- The route sits behind the site's per client limit. Every refusal answers `token_invalid`.
  The access log holds the route pattern, never the raw path.
- The new risk: a token in a mailbox is the whole proof. Whoever reads that mailbox within the
  hour confirms the change, from any browser. That includes a shared or forwarded mailbox and
  a stranger whose address the person mistyped. That stranger takes the login for their address.
- The mitigations:
  - the change notice to the old address, which detects the change after it happened and does
    not prevent it
  - the short life of one hour
  - single use, so a replayed link fails
  - one pending token per account
  - the per account limit on mail change requests
- Recovery after a wrong confirmation is the site's own path. The notice carries no link that
  changes anything, so a read notice cannot be turned into an attack.

### Account deletion

- Decided by the owner on 2026-11-29:
  - A deletion has a grace period with revocation. `POST delete` queues the deletion and sends
    the deletion notice mail. The account is removed after the period, unless the person
    revokes.
  - Revocation is `POST delete/revoke` without a session. The proof is the token from the
    notice mail, single use and bound to the account.
  - Login is blocked during the period, with the one generic login answer, and every session
    ends at the request.
  - The removal runs from an external cron, in Kubernetes a CronJob. No job lives in the process.
  - `DeleteData(ctx, accountID) error` is the app's removal hook, called at the end of the
    period.
- The names, the default period and the store methods below are this doc's proposal for the
  code.
- `POST delete` takes `current_password`. It is an authenticated action: it needs a session and
  the current password, and no TOTP code in this round.
- The grace period is `Config.DeleteGrace`. Zero means `DefaultDeleteGrace`, proposed as 7 days,
  and a negative value is refused. The queued deletion holds its due time.
- The hooks of the site mirror `AllowSignup`:
  - `HandlerConfig.AllowDelete(r *http.Request, accountID string) error` sits next to
    `AllowSignup`. It runs before the deletion is queued and can refuse it. A returned
    `*api.Error` is answered as it is, any other error as 403 without its text, nil allows.
  - `DeleteData(ctx, accountID) error` is the site's removal of its own data, called by the
    removal job when the grace period ends.
- The order: method, origin, strict body, session, account limit (`Peek`), password check,
  `AllowDelete`, queue, drop the pending mail change tokens, put the revoke token, end sessions,
  answer. The hook follows the password check, so a refusal tells nothing to a stranger.
- The answer is a 200 with the due time. The notice mail is sent after the answer.
- Interfaces on `page.Store`, each with its reason:
  - `QueueDeletion(ctx, id, due) (queued bool, err error)`: marks the account. A repeat keeps
    the first due time and reports `queued` false, so the notice is sent once.
  - `ClearDeletion(ctx, id, now)`: the revocation. The store holds the state, so govue needs a
    way to undo it. It acts only before the due time, so a revoke never races a claim.
  - `ClaimDeletions(ctx, now, limit, lease)`: returns the ids whose due time passed and marks
    them claimed until `now` plus `lease`. A claimed account is not returned again before the
    lease ends. Nothing else in the interface can find due accounts, and the claim keeps two
    overlapping runs apart.
  - `DeleteAccount(ctx, id)`: deletes or anonymises the account, the site's choice, with the
    rows it keeps with it, such as the OIDC links. It acts only on an account still queued
    and due.
- The state during the period: every session ends at the request, through the `EndSessions`
  callback of the password change, after the store commit, the caller's too. Login stays
  refused with the one generic login answer: the site's `FindByLogin` answers `ErrNotFound` or
  an empty `PasswordHash` for a queued account, which `account.Store` already allows, so
  `account` changes nothing. A pending mail change of the account answers `token_invalid`.
- Revocation: `POST delete/revoke` takes the token from the deletion notice and nothing else.
  It needs no session, calls `ClearDeletion`, answers an empty 200 and starts no session. Every
  unknown, expired, used or foreign token answers `token_invalid`.
- The revoke token is 32 random bytes in the link query. Only SHA-256 over a domain separator of
  its own and the token is stored, with the account id, so it cannot confirm a mail change. It
  is single use and expires at the due time. A new request replaces it.
- The removal job is one function, `Handlers.RunDeletions(ctx) (removed int, err error)`. It is
  a one shot run for an external cron. govue ships no binary and no CronJob: the site writes a
  small `cmd` that builds its handlers, calls `RunDeletions` once and exits, and its own chart
  holds the CronJob. govue starts no goroutine and no ticker for it.
  - A run claims the due accounts through `ClaimDeletions` in batches of 100 and ends when a
    claim returns nothing, so it exits with `0` and a nil error when nothing is due.
  - Per account it calls `DeleteData` and then `DeleteAccount`. The data goes first, so a
    failure leaves the account queued as the handle for a later run.
  - A failure is logged by type, the run goes on with the next account, and the returned error
    joins the failures, so the `cmd` can exit non zero.
  - Idempotent and safe when two runs overlap: the claim hides an account from the other run,
    `DeleteData` must tolerate a repeat, and `DeleteAccount` acts once.
  - The lease is `Config.DeleteLease`. Zero means `DefaultDeleteLease`, proposed as 15 minutes.
    A crashed run releases its accounts when the lease ends. Keep it below the cron interval,
    or a failed account waits for a second run.
- The deletion notice goes to the login the account had, read from the session identity before
  the request. It holds the revoke link, the due time and what was requested. It holds no other
  link and no data of the account. No mail follows the removal.
- The Vue form is `GovueDeleteForm`: a password field and a `GovueConfirmDialog` that names the
  consequence and the period before the request leaves. A wrong password shows the
  `invalid_credentials` text and a 429 names the wait from `retryAfter`. After a 200 the view
  emits `queued` and says the due time and that the mail holds the revoke link.
- Security considerations:
  - Re-authentication: a session alone does not queue a deletion. The current password goes
    through `VerifyPassword`, a wrong one answers 403 `invalid_credentials`, as for the
    password change, and the per account limit counts wrong attempts only.
  - No deletion via GET: both routes accept POST only and answer 405 to anything else, so no
    link, image, prefetch or mail scanner queues or revokes a deletion.
  - CSRF: `delete` runs `net/http.CrossOriginProtection` and a strict JSON body, and sits
    behind the session bound `csrf.Protector` middleware. The form sends the token through
    `createClient`'s `csrfToken`. `delete/revoke` has no session, so it keeps the origin check
    and the per client limit, and a forged request needs the token.
  - Pending tokens: `Drop` removes the pending mail change of the account at the request,
    since that record holds the new address. A token that survives fails anyway. The revoke
    token is put after the drop.
  - The new risk: the revoke token in a mailbox is the whole proof of the revocation. The harm
    is bounded: whoever holds it can only keep the account.
  - A thief with a session and the password can queue a deletion. The notice goes to the
    address, and the owner revokes within the period.
  - The app's own data: `AllowDelete` can refuse a deletion, and `DeleteData` removes the data
    when the period ends. `page.Store` reaches the account only.
  - The job: govue mounts no route that runs or speeds up a removal, so no request can force
    one. The run uses the site's own store credentials. A revoke acts only before the due time
    and a claim only after it, so a revoked account never loses its data.
  - Idempotent result: a repeated request answers the same 200 with the first due time, and a
    repeated revoke answers `token_invalid`. A request after the sessions ended answers 401.
  - Notice mail: sent after the answer. A send failure is logged by type and does not undo the
    queued deletion.

### Password and rate limit

- The password change is the existing route. Its 403, its 400 `new_password` details and its
  409 `stale` stay. Nothing about a wrong password differs between accounts.
- The check tells right from wrong, so it needs a limit that the client address alone cannot
  give: a stolen session sits behind one address. The limit is per account id.
- Pattern from the `ratelimit` package doc: `Peek` before the derivation refuses an account
  over budget, and `Take` runs only after a wrong password. A right password spends nothing.
- The default is a burst of five wrong attempts refilled over fifteen minutes, shared by the
  password change, the mail change and the deletion. The per client limit stays in the site's
  chain too.
- The limit is the new field `HandlerConfig.AccountLimiter`, a `*ratelimit.Limiter`, next to the
  per client limit that the site mounts today. Nil means the default above, so no existing
  consumer changes. A site sets its own limiter to change the budget. `account` then imports
  `ratelimit`, which imports the standard library only.
- A mail change request also takes one token from the same limiter under its own key, so a
  stolen session cannot send mail in a loop. The password change route uses the limiter too.
- A refused attempt answers 429 with `Retry-After`, no wrong password and no lost session.

### Sessions after a password change

- Unchanged: every session of the account ends, device sessions with them, the caller's too.
  The commit comes first, then `EndSessions`. The outcomes of `ChangePassword` stay. One rule
  for every session keeps today's handler as it is.
- The view emits `changed` after a 200 and says the person signs in again. It starts no session.
- A mail change ends no session. It notifies the old address.

### CSRF and bearer clients

- Every POST except `email/confirm` and `delete/revoke` runs
  `net/http.CrossOriginProtection` inside the handler, as `account.Handlers` does, and sits
  behind the site's session bound `csrf.Protector` middleware. The two routes keep the origin
  check only, see the security sections.
- The Vue client sends the token through `createClient`'s `csrfToken`.
- The OIDC link is a browser redirect and needs a cookie session. A bearer client
  (`isBearerClient`) gets no link control, as `GovuePasskeyButton` gets no button.

### How the OIDC control learns whether OIDC is configured

- Not from a build flag and not from the page. `GET info` answers `oidc.enabled`, true only
  when the site passed the OIDC config, and `oidc.linked` for this account.
- The control renders nothing when disabled and shows the linked state instead of a button
  when linked. Without unlinking, that state is final.
- A link never matches or merges by the provider's mail address. The pair issuer and subject is
  the identity. An identity that belongs to another account fails with one generic answer.
- `oidc.Login` gets an additive field, set only by the link handler and read by the callback.
  A zero value means a sign in, and existing callers keep compiling. `Next` stays a path:
  a marker in it is a hack.

### Vue side

- `GovueAccountView` takes a `client`, calls `GET info` once and renders the sections.
  It shows a skeleton while loading and `GovueErrorState` on failure.
- `GovuePasswordForm`, `GovueEmailForm`, `GovueOidcLink`, `GovueDeleteForm` and
  `GovueEmailConfirm` are the sections. Each is usable alone, takes the `client` and a `path`
  override, and is hidden by a `false` flag of `info` or a prop.
- `GovueEmailConfirm` reads the token from the link and posts it. It needs no session and is
  mounted on its own page, outside `GovueAccountView`.
- `GovueDeleteRevoke` is the same shape for `delete/revoke`: it reads the token from the link
  in the deletion notice, posts it and says the deletion is cancelled. No session, no
  `GovueAccountView`: login is blocked during the grace period.
- They build on `GovueCard`, `GovueField`, `GovueInput`, `GovueButton`, `useForm` and
  `localizeError`. Texts go into `en.ts`, `de.ts` and `deFormal.ts` under `govue.account`.
  The server message is never shown, the code decides the text.
- Tests per control: visible and hidden, English and German, `light` and `dark` through
  `useTheme`. jsdom computes no contrast, so the token contrast test stays the colour check and
  the components use role tokens only.

### wishlist follow-up

- wishlist replaces `POST link`, the `oidc_enabled` field of its session answer and the
  `Next` marker with this block. Its `IdentityBackend` becomes the `OIDCLinks` adapter.
- wishlist has no mail change in the files read. It adds the six `page.Store` methods and a
  pending table. It writes its `DeleteData`, a small `cmd` that calls `RunDeletions`, and the
  CronJob in its own chart.

## Alternatives

- Each site builds its own page. Dropped: the website rule forbids it, and the copies drift.
- Put the routes into `account.Handlers`. Dropped: `account` would import `mail`, the pending
  store and the OIDC glue, and a site that needs only a password form would carry them.
- Add `SetLogin` to `account.Store`. Dropped: tests pin the six methods on purpose, and every
  adapter would break for a feature it may not offer.
- A stateless HMAC token for the mail change. Dropped: single use needs state, and a replayed
  link must fail.
- A mail change that takes effect at once and notifies. Dropped: a typo locks the person
  out, and the acceptance criteria ask for confirmation through the new address.
- Confirm through a GET of the link. Dropped: a scanner that follows links would confirm.
- Confirm only with a session. Dropped: the mail is often read on another device, and the owner
  chose the token alone. The cost is the risk named in the security section.
- A TOTP code for the mail change. Dropped for this round: it matches the password change.
- A separate login and mail address, both editable. Dropped: the store holds one `Login`, and
  the owner decided that the mail address is the login identity.
- Leave deletion for a later issue. Dropped: the owner put it into the first round, and each
  site would build the password check and the ending of the sessions again.
- Delete at once. Dropped: the owner chose a grace period with revocation, so a stolen session
  or a wrong click cannot destroy an account with no way back.
- An in process removal job started by govue, as `optin.RunPurge`. Dropped: the owner chose an
  external cron, a CronJob in Kubernetes. A ticker also runs once per replica and stops with the
  pod, and a one shot run shows in the job history of the cluster.

## Open questions

None. The owner answered every question on 2026-11-29.

## Related

- [govue](govue.md): "Local accounts", "Passkeys", "Waitlist with double opt-in", "Mail".
- [0001 Device token sessions](../adr/0001-device-token-sessions.md): the bearer and CSRF
  boundary that the link control respects.
