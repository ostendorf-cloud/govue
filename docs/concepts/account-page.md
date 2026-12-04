# Account page

The design of the account page building block, issue 301. The owner answered every open
question on 2026-11-29. The concept is accepted before any code is written. The page is long on
purpose: it holds every decision of one block, and the length is accepted. No ADR splits it up
now.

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
- One shared per account limiter guards the password change, the mail change and the deletion.
  One key counts wrong passwords for all three, and one key counts mail change requests. The
  sharing needs the site to pass one limiter value to `page.Config` and `account.HandlerConfig`.
- A mail change takes effect only after the new address confirmed it, and the token in the mail
  is the whole proof, with no session.
- A confirmed mail change sends a notice mail to the old address.
- A deletion needs the current password and ends every session of the account.
- A deletion is queued, with a notice mail, and runs after a grace period of 7 days by default.
  The person can revoke it through the mail until then.
- A queued deletion survives a restart and a second replica: the revoke token lives in the site's
  store, in the same call that queues the deletion.
- A queued account cannot sign in by any path, password, OIDC or passkey, and a session left over
  from it is refused as well, by the site's own session lookup. A revoke ends the sessions again,
  so a session that survived is not revived.
- The site can refuse a deletion through `AllowDelete` and removes its own data through
  `DeleteData`.
- One function, `RunDeletions`, removes the due accounts. It is idempotent, safe when two runs
  overlap and exits when nothing is due. An external cron calls it, and govue runs no job.
- An account without a password hash sees no control that needs a password, and `info` says so.
- Tests pin the visible and the hidden state of every control, in light and dark mode, in
  German and English.
- The module README documents the block and carries an example.
- wishlist drops its own link code for the block in a follow-up pull request.

## Non goals

- Deleting the site's own data. The site removes it in `DeleteData`, and govue never reaches it.
- Unlinking for an account without a password, which would need a sign in through the provider
  as the proof. The unlink of the list below always asks for the current password.
- Registration and login pages. `GovueSignupForm` and `GovueLoginForm` stay as they are.
- Passkey management and TOTP re-enrolment. The view leaves a slot for them.
- A TOTP code for the mail change or the deletion. Not in this round.
- Giving a password to an account that has none. `SetPasswordHash` refuses it on purpose.
- Any mail text. The site writes every word, as with `optin`.
- A new store schema. The site keeps its tables.
- A shared store for several replicas. The shipped `MemoryStore` is per process.

## Approach

### What govue has today

- `account`: `Service.ChangePassword`, `Handlers.ChangePassword`, `Store` with six methods,
  `Identity{ID, Login}`. A wrong current password is 403 `invalid_credentials`. A change ends
  every session, the caller's too, through `ServiceConfig.EndSessions`. When that callback
  fails after the commit, the answer is 200 with `sessions_ended: false`.
- `account.Store` has no method that changes a login or deletes an account. It is pinned by
  tests on purpose.
- `account.Service` has no password only check. `Login` and `ConfirmTOTP` need a code.
- `account.Store.FindByLogin` may answer `ErrNotFound` or an empty `PasswordHash` for an account
  that must not log in. `passkey.Store.FindByUserHandle` answers `ErrNotFound` for the same.
- `oidc`: `Provider.AuthCodeURL`, `NewLogin`, `Handlers.Callback` with a `StartSession`
  callback. It has no link mode. wishlist tells a link from a sign in by a marker in `Login.Next`.
  `Callback` hands `StartSession` no `Login`.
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
| `GET info` | Answers `login`, `password`, `has_password`, `email`, `delete`, `oidc` |
| `POST password` | `account.Handlers.ChangePassword`, with the account limiter, see below |
| `POST email` | Starts a mail change, always 202 |
| `POST email/confirm` | Takes the token from the mail link, changes the login, needs no session |
| `POST oidc/link` | Answers `{"redirect": provider url}` for a signed in account |
| `POST oidc/unlink` | Takes `{id, current_password}`, removes one linked identity, 204. Needs `OIDCConfig.Identities` |
| `POST delete` | Queues the deletion of the signed in account after the current password |
| `POST delete/revoke` | Takes the notice token, cancels the deletion, ends sessions. No session |

- `oidc` in `info` is `{enabled, linked}`. `has_password` is false for an account whose store
  record has no password hash.
- With several providers `oidc` adds `providers`, a list of `{name, label}` in configured order,
  and `POST oidc/link` takes `{"provider": "<name>"}`. The routes are `/login/<name>` and
  `/login/<name>/callback`, the variables `OIDC_PROVIDERS` and `OIDC_<NAME>_*`, see the README.
  The login cookie carries the provider name, and a callback refuses the login of another
  provider before it checks the state. `linked` stays one boolean.
- With `OIDCConfig.Identities` set, `oidc` adds `unlink: true` and `identities`, a list of
  `{id, provider, label}`. The `id` is the site's opaque handle, the label the provider name, and
  neither holds an issuer, a subject or an address. The unlink needs the cookie session, CSRF, the
  current password and no bearer client. A wrong password and a missing one are the same 403, an
  unknown handle is 404 and the last sign in method of a passwordless account is 409
  `last_sign_in_method`. "The identity list and the unlink" in `govue.md` has the reasoning.
- The finish of a link is the site's OIDC callback, an `oidc.Handlers` value whose
  `StartSession` links the identity instead of starting a session. wishlist does this today.
  The callback tells a link from a sign in by an additive field of `oidc.Login`, see below.
- The site implements:
  - `account.Store` as now, for the user store.
  - `page.Store`, six methods, listed below.
  - `page.PendingStore`, three methods, for the mail change token only, with a `MemoryStore`
    shipped. No SQL store, as with `optin`: the package doc has the schema. `MemoryStore` is per
    process, so several replicas break a confirm that lands on another replica, as the `contact`
    and `optin` docs say for their limits. A site with several replicas implements the interface
    over its own database.
  - `mail.Sender` and four text functions: the confirmation mail, the mail to a taken address,
    the change notice to the old address and the deletion notice with the revoke link.
  - For deletion: `DeleteData(ctx, accountID) error`, the site's removal of its own data.
  - `CurrentIdentity`, the callback `account.HandlerConfig` already takes.
  - For OIDC: a `*oidc.Provider`, an `oidc.LoginStore` (`*session.Codec` fits) and
    `OIDCLinks`, see "OIDC link".
  - The same refusal of a queued account in every sign in path, see "Login is blocked on every
    path".
- Normalising a login stays the site's: `Config.Normalize` runs before every lookup and write.
- A control is on when its marker field is set: `Password` for the password form, `Pending` for
  the mail change, `DeleteData` for the deletion and `OIDC` for the link. A control that is on
  and lacks a field it needs is a config error from `page.New`, never a silent off. "Config by
  control" lists the fields. `info` reports what is on.
- New in `account`, all additive:
  - `Service.VerifyPassword(ctx, identity, password)`: `identity` is an `account.Identity`, as
    in `ChangePassword`, since `account.Store` has no lookup by id. It looks the account up by
    `identity.Login`, compares the id and runs one Argon2id derivation, the same work for an
    unknown account. It answers `ErrInvalidCredentials` for every refusal. `ErrHashingBusy` and
    a store failure stay their own errors. A queued account is unknown to `FindByLogin`, so it
    fails here too. The mail change and the deletion need it.
  - `Service.HasPassword(ctx, identity)`: true when the stored hash is not empty. `info` needs it.
  - `Service.EndSessions(ctx, id)`: the existing `ServiceConfig.EndSessions` call with its
    timeout, returning the callback error as it is. It does not return
    `ErrSessionsNotEnded`, whose text says "password changed". `page` wraps a failure in its own
    `page.ErrSessionsNotEnded`, whose text says the change stands and ending the sessions
    failed. It serves the deletion and its revocation alike. The existing error stays as it is.
  - `WrongPasswordKey(id string) string`: the one limiter key for wrong passwords, see
    "Password and rate limit".
  - `account.HandlerConfig.AccountLimiter`, see "Password and rate limit".

### Interfaces and mounting

One block per kind. Names and defaults are this doc's proposal for the code.

The site's stores:

```go
// TokenHash is SHA-256 over a domain separator and the token. Never the token.
type TokenHash [32]byte

type Store interface {
    // LoginTaken reports whether any account holds the login, the caller's own included.
    // It takes no id, so the mail change handler answers the case of the caller's own login
    // before it calls this.
    LoginTaken(ctx context.Context, login string) (bool, error)
    // SetLogin is a compare and set. It answers page.ErrConflict for an oldLogin that changed,
    // a taken newLogin and a queued account. Any other error is a store failure.
    SetLogin(ctx context.Context, id, oldLogin, newLogin string) error
    // QueueDeletion marks the account, stores the hash and the due time in one step.
    // A repeat changes nothing and returns queued false with the stored due time.
    QueueDeletion(ctx context.Context, id string, hash TokenHash, due time.Time) (
        queued bool, stored time.Time, err error)
    // ClearDeletion undoes the queue of the account that holds the hash, before its due time,
    // and returns the id of that account. page.ErrNotFound when the hash is unknown, used or
    // late.
    ClearDeletion(ctx context.Context, hash TokenHash, now time.Time) (accountID string, err error)
    // ClaimDeletions returns the ids due at now and hides them until now plus lease.
    ClaimDeletions(ctx context.Context, now time.Time, limit int, lease time.Duration) (
        ids []string, err error)
    // DeleteAccount removes or anonymises a claimed account with its rows.
    DeleteAccount(ctx context.Context, id string, now time.Time) error
}

// Change is the one pending mail change of an account. The record holds the mail change
// and nothing else, so it carries no kind.
type Change struct {
    AccountID, OldLogin, NewLogin string
    Expires                       time.Time
}

type PendingStore interface {
    // Put stores the record and replaces an earlier one of the same account.
    Put(ctx context.Context, hash TokenHash, c Change) error
    // Take deletes and returns the record in one step. page.ErrNotFound when unknown or expired.
    Take(ctx context.Context, hash TokenHash, now time.Time) (Change, error)
    // Drop removes the pending record of the account, if any.
    Drop(ctx context.Context, accountID string) error
}

type OIDCLinks interface {
    Linked(ctx context.Context, id string) (bool, error)
    // Link adds the identity. It reports false when another account holds it.
    // Linking the same identity to the same account again reports true.
    Link(ctx context.Context, id, issuer, subject string) (linked bool, err error)
}
```

The config. A zero field means the default in its comment:

```go
type Config struct {
    // Required.
    Accounts        *account.Service // VerifyPassword, HasPassword, EndSessions
    Store           Store
    CurrentIdentity func(r *http.Request) (account.Identity, bool, error)

    // Used by the mail change and the deletion. Nil: DefaultAccountLimiter(), private to the page.
    // Sharing the budget with POST password needs the site to pass one value to this field and
    // to account.HandlerConfig, see "Password and rate limit".
    AccountLimiter *ratelimit.Limiter

    // Logs the failures named "logged by type". Nil: a logger that discards.
    Logger *slog.Logger

    TrustedOrigins []string                  // nil: same origin only, as account.HandlerConfig
    MaxBodyBytes   int64                     // 0: account.DefaultMaxBodyBytes
    Normalize      func(login string) string // nil: the login as given
    Password       bool                      // false: no password form, info says password false

    // Shared by the mail change and the deletion.
    Sender mail.Sender
    From   string // required with Sender

    // Mail change. On when Pending is set.
    Pending        PendingStore
    ConfirmURL     string             // the site's confirm page, the package appends ?token=
    MailLimiter    *ratelimit.Limiter // global ceiling, nil: 50 per hour, never refunded
    MailboxLimiter *ratelimit.Limiter // per mailbox key, nil: 3 per hour
    Changed        func(ctx context.Context, accountID, newLogin string) error // nil: none

    // Deletion. On when DeleteData is set.
    DeleteData  func(ctx context.Context, accountID string) error
    AllowDelete func(r *http.Request, accountID string) error // nil: allow
    RevokeURL   string        // the site's revoke page, the package appends ?token=
    DeleteGrace time.Duration // 0: DefaultDeleteGrace, 7 days. Below one hour or negative: refused

    // Each text function is required by the control that sends it, see "Config by control".
    Texts Texts

    OIDC *OIDCConfig // nil: no link control
}

type OIDCConfig struct {
    Provider  *oidc.Provider  // one provider, exclusive with Providers
    Providers *oidc.Set       // several providers by name, exclusive with Provider
    Logins    oidc.LoginStore // required
    Links    OIDCLinks       // required
    Landing  string          // a path on the site, empty: the account page path
}

// Texts are the four mails. Each returns the message for the address it gets. The package
// appends ?token= and the token to ConfirmURL or RevokeURL and hands the link over.
// A function that no enabled control sends may be nil.
type Texts struct {
    Confirm  func(to, link string) mail.Message
    Taken    func(to string) mail.Message
    Notice   func(to, newLogin string, at time.Time) mail.Message
    Deletion func(to, link string, due time.Time) mail.Message
}

// ErrNotFound is what Store and PendingStore answer for an unknown, used or expired hash. The
// package has its own, as account and passkey each have theirs. An adapter maps its own
// not found error to this one.
var ErrNotFound = errors.New("page: not found")

// ErrConflict is what SetLogin answers when the compare fails: the login changed meanwhile, the
// new login is taken or the account is queued. The handler answers token_invalid for it and
// 500 for every other error.
var ErrConflict = errors.New("page: conflict")
```

Config by control. `page.New` checks it and returns an error that names the missing field. A
control that is on and lacks a field is never a silent off:

| Field | Password form | Mail change | Deletion | OIDC link |
| --- | --- | --- | --- | --- |
| `Accounts`, `Store`, `CurrentIdentity` | required | required | required | required |
| `Password` | marker | not used | not used | not used |
| `Pending` | not used | marker | optional, see below | not used |
| `DeleteData` | not used | not used | marker | not used |
| `OIDC` | not used | not used | not used | marker |
| `Sender`, `From` | not used | required | required | not used |
| `ConfirmURL` | not used | required | not used | not used |
| `Texts.Confirm`, `.Taken`, `.Notice` | not used | required | not used | not used |
| `RevokeURL`, `Texts.Deletion` | not used | not used | required | not used |
| `AccountLimiter` | not used | defaulted | defaulted | not used |
| `MailLimiter`, `MailboxLimiter` | not used | defaulted | not used | not used |
| `DeleteGrace` | not used | not used | defaulted | not used |
| `AllowDelete`, `Changed` | not used | `Changed` optional | `AllowDelete` optional | not used |
| `Logger` | optional | optional | optional | optional |

- A site with the deletion and no mail change leaves `Pending`, `ConfirmURL` and the three
  mail change texts empty. Step 6 of the deletion is skipped, since no mail change can be
  pending. `info` says `email` false.
- A site with a mail change and no deletion leaves `DeleteData`, `RevokeURL` and `Texts.Deletion`
  empty. `info` says `delete` false. It still implements the four deletion methods of
  `page.Store`, since the interface is one. They may return an error that is never called. A
  split into two interfaces is left out of this round, and `pagetest` skips the deletion cases
  for a config without `DeleteData`.
- `Pending` set without `Sender` and `From` is a config error. So is `DeleteData` set without
  `Sender`, `From`, `RevokeURL` and `Texts.Deletion`. The mail change and the deletion share the
  sender and nothing else.
- A nil `AccountLimiter` gets `DefaultAccountLimiter()`, which belongs to the page alone. The
  password change of `account.HandlerConfig` then keeps no per account limit and the budget is
  not shared. The shared budget of the Goals needs the site to pass one limiter value to both
  fields. The README example does so.
- `Logger` is a `*slog.Logger` in `Config` and in `JobConfig`. Nil means a logger that discards.
  The package never builds a logger that writes.

The handlers, one method per route, as `account.Handlers` does. A site mounts the two groups
differently:

```go
h, err := page.New(cfg)

// Behind the site's session middleware and csrf.Protector.Middleware.
h.Info()     // GET
h.Email()    // POST
h.OIDCLink() // POST
h.Delete()   // POST

// Outside csrf.Protector and outside any session check: no session, no token to bind.
// Each keeps its own origin check. The site mounts the per client limit in front of both.
h.EmailConfirm() // POST
h.DeleteRevoke() // POST
```

The job for the external cron is a package function with its own small input, so the `cmd`
builds no handlers and needs no `CurrentIdentity`:

```go
type JobConfig struct {
    // Store and DeleteData are required. RunDeletions returns an error for a nil one.
    Store      Store
    DeleteData func(ctx context.Context, accountID string) error

    // 0: DefaultDeleteLease, 15 minutes. Below one minute or negative: refused with an error.
    Lease time.Duration

    // Nil: a logger that discards.
    Logger *slog.Logger
}

removed, err := page.RunDeletions(ctx, page.JobConfig{Store: s, DeleteData: f})
```

- `POST password` stays `account.Handlers.ChangePassword`, mounted by the site as today.
- The access log holds the route pattern, never the raw path, for the two session-less routes.
- `account.HandlerConfig` gets one additive field, `AccountLimiter *ratelimit.Limiter`. Nil means
  no per account limit, which is today's behaviour, so no existing consumer changes.

### Mail change

- The mail address is a login identity: `Record.Login` is the address, so a new address is a
  new login. wishlist does it, and a site whose login is no address leaves the mail control off.
- `POST email` takes `current_password` and `new_email`. The order:
  1. method, origin, strict body, session
  2. `Peek` of the wrong password key of the account, 429 when over budget
  3. password check, a wrong one takes a token from that key and answers 403
  4. `Take` from the mail request key of the account, 429 when over budget
  5. address check, 400
  6. per mailbox limit through `mail.MailboxKey`, refused answers the same 202 and sends nothing
  7. global ceiling, never refunded, refused answers 429 for every address alike
  8. token, `PendingStore.Put`, a failure answers 500 and nothing is sent
  9. answer 202, then send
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
- Confirm is a POST from the page after a click on a button, never a GET of the link and never
  a POST on load. A mail scanner that fetches the link does not confirm, and neither does one
  that runs the page script. Every unknown, expired or used token answers one code,
  `token_invalid`.
- A confirmation never logs the visitor in. It starts no session, sets no cookie and calls no
  `StartSession`. It answers an empty 200.
- `SetLogin` compares the old login. A login that changed meanwhile, a new address taken in
  between and a queued account make it return `page.ErrConflict`, and the handler answers
  `token_invalid` for it too.
- `Take` has deleted the token when `SetLogin` runs. Any `SetLogin` error that is no
  `page.ErrConflict` is a store failure and answers 500 `internal` with a generic text. The
  token is not put back, since a put back would open a second use. The person asks again, the
  old link is dead, and a new request costs one mail within the limits.
- After the change the site's `Changed(ctx, accountID, newLogin)` callback refreshes or ends
  the sessions it holds. It gets no request and no response writer, so it cannot start a
  session. The page itself ends no session. A site whose session holds the login must refresh
  or end its sessions in `Changed`, because `VerifyPassword` looks the account up by that
  login and the old one no longer matches. The example ends every session of the account. A
  failure is logged by type and does not undo the change.
- The old address gets a change notice after every confirmed change. It is not optional: a
  missing text function is a config error. The mail holds:
  - no token
  - no link that changes anything, no undo and no confirm link
  - what changed, the login of the account, and when
- The notice is sent after the answer, in a goroutine, like the confirmation. A send failure is
  logged by type and does not undo the change.
- Mail bombing: the per account request key, the per mailbox limit through `mail.MailboxKey`,
  and a global hourly ceiling that is never refunded, as in `contact` and `optin`.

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
- The token is in the link query, so the ingress and proxy logs of the site's page host hold it.
  The page strips it from the address bar with `history.replaceState` right after reading it
  and keeps it in memory for a retry.
  The default `Referrer-Policy` of govue, `strict-origin-when-cross-origin`, already keeps the
  query out of a cross origin request. A single use token that expires in one hour limits what
  a log reader can do with it.
- The new risk: a token in a mailbox is the whole proof. Whoever reads that mailbox within the
  hour confirms the change, from any browser. That includes a shared or forwarded mailbox and
  a stranger whose address the person mistyped. That stranger takes the login for their address.
- The mitigations:
  - the change notice to the old address, which detects the change after it happened and does
    not prevent it
  - the short life of one hour
  - single use, so a replayed link fails
  - the click on a button, so a scanner that runs the page script does not confirm. A script
    that drives a browser and clicks every button defeats this, and nothing on the page can
    tell it from a person
  - one pending token per account
  - the per account limits on password guesses and on mail change requests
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
- The names, the default period and the store methods are this doc's proposal for the code.
- `POST delete` takes `current_password`. It is an authenticated action: it needs a session and
  the current password, and no TOTP code in this round.
- The grace period is `Config.DeleteGrace`. Zero means `DefaultDeleteGrace`, proposed as 7 days.
  A negative value and a value below the mail change token life of one hour are refused. The
  queued deletion holds its due time.
- The hooks of the site mirror `AllowSignup`:
  - `Config.AllowDelete(r *http.Request, accountID string) error` runs before the deletion is
    queued and can refuse it. A returned `*api.Error` is answered as it is, any other error as
    403 without its text, nil allows. It runs on every request that passes the password check.
  - `DeleteData(ctx, accountID) error` is the site's removal of its own data, called by the
    removal job when the grace period ends.
- The revoke token is made in one place and stored in one call. The handler draws 32 random
  bytes from `crypto/rand` and hashes them with a domain separator of its own, so the token
  cannot confirm a mail change. `QueueDeletion` stores the hash with the queue state and the due
  time. There is no state with a queue and no token, and no token without a queue. The token
  never sits in `PendingStore`, so a restart or a second replica cannot lose it.
- The order of `POST delete`. Every step is safe to interrupt:
  1. method, origin, strict body, session through `CurrentIdentity`, which refuses the session of
     a queued account, see "Login is blocked on every path"
  2. `Peek` of the wrong password key of the account, 429 when over budget
  3. password check through `VerifyPassword`, a wrong one takes a token from that key and
     answers 403
  4. `AllowDelete`, after the password check, so a refusal tells nothing to a stranger
  5. `QueueDeletion` with the new hash and the due time
  6. `PendingStore.Drop` for the account, skipped without a `PendingStore`
  7. end the sessions through `Service.EndSessions`
  8. answer 200 with `due` and `sessions_ended`
  9. send the notice, when step 5 reported `queued` true
- A repeat of `POST delete` after the first one queued cannot reach step 3. `CurrentIdentity`
  refuses the session of a queued account in step 1, and `VerifyPassword` could not find the
  account either, since `FindByLogin` refuses it. A repeat therefore answers the 401 of a dead
  session, sends no mail and spends nothing from the wrong password budget.
- What each failure answers:
  - Steps 1 to 4: the answers of the password change. Nothing changed.
  - Step 5 fails: 500 with a generic text. Nothing changed, and the person repeats the request.
  - Step 5 reports `queued` false: a concurrent request of the same account queued it between
    this request's step 1 and step 5. The new hash is discarded, the answer carries the stored
    due time, and no mail is sent. Steps 6 and 7 run, which does no harm.
  - Step 6 fails: logged by type and ignored. `SetLogin` refuses a queued account, and the token
    life of one hour is below the grace period, so a leftover token is dead before a revoke can
    bring the account back.
  - Step 7 fails: the queue stands and the answer is 200 with `sessions_ended` false, as the
    password change answers. The log holds the cause and the wrapped error is
    `page.ErrSessionsNotEnded`. A leftover session is refused while the account is queued,
    because the site's session lookup refuses it, see "Login is blocked on every path". It is
    not dead for good: a revoke un-queues the account, so the revoke handler ends the sessions
    again, see "Revocation". Nothing retries step 7. `RunDeletions` removes no session row
    itself. The site's `DeleteAccount` removes the session rows it keeps when it removes the
    account.
  - Step 9: the mail goes out when the request ends, whatever the answer was, and only when this
    request stored the token. A send failure is logged by type and does not undo the queue.
- A failed notice has no cure inside the block. The first request stored only the hash, so the
  link cannot be rebuilt, and a second token would replace the first and kill the link of a
  mail that did arrive. The rule is the smaller one: a queued deletion sends no second mail.
  The person who got no mail asks the site, or lets the period run. The account is gone after
  the period, which is what the person asked for.
- Interfaces on `page.Store`, each with its reason:
  - `QueueDeletion(ctx, id, hash, due) (queued bool, stored time.Time, err error)`: marks the
    account and stores the hash and the due time in one step. A second call, which only a race
    produces, keeps the first hash and due time and reports `queued` false with the stored due
    time.
  - `ClearDeletion(ctx, hash, now) (accountID string, err error)`: the revocation. The store
    finds the account by the hash, clears the queue state and the hash, and acts only before the
    due time, so a revoke never races a claim. It returns the account id, so the revoke handler
    can end the sessions. An unknown, used or late hash returns `page.ErrNotFound`.
  - `ClaimDeletions(ctx, now, limit, lease)`: returns the ids whose due time passed and marks
    them claimed until `now` plus `lease`. A claimed account is not returned again before the
    lease ends. Nothing else in the interface can find due accounts, and the claim keeps two
    overlapping runs apart.
  - `DeleteAccount(ctx, id, now)`: deletes or anonymises the account, the site's choice, with the
    rows it keeps with it, such as the OIDC links and the session rows. It acts only on an
    account still queued and due.
- The state during the period: every session ends at the request, the caller's too. Login is
  refused on every path and a session that survived is refused by the site's session lookup,
  see the next subsection. A pending mail change of the account answers `token_invalid`.
- Revocation: `POST delete/revoke` takes the token from the deletion notice and nothing else.
  It needs no session. The order:
  1. method, origin, strict body, token hash
  2. `ClearDeletion`, which returns the account id
  3. end the sessions through `Service.EndSessions` for that id, so a session that survived a
     failed step 7 of the deletion is not revived by the un-queue
  4. answer 200 with `sessions_ended` and start no session
- Every unknown, expired, used or foreign token answers `token_invalid`. A store failure in
  step 2 answers 500 with a generic text, and the token is intact because `ClearDeletion` is
  the single step. The same link works on a retry. This differs from the mail change, where
  `Take` has already deleted the token.
- A failure of step 3 follows the rule of the other routes: the answer is 200 with
  `sessions_ended` false, the log holds the cause by type and the wrapped error is
  `page.ErrSessionsNotEnded`, the one sentinel of the deletion too, whose text only says that
  the change stands. The revocation stands and cannot be retried, since the token is
  used. The residue is named: a session that survived two failures lives until the person
  changes the password, which ends every session. The revoke page says so, see "Vue side".
- The removal job is one function, `page.RunDeletions(ctx, JobConfig) (removed int, err error)`.
  It is a one shot run for an external cron. govue ships no binary and no CronJob: the site
  writes a small `cmd` that opens its store, calls `RunDeletions` once and exits, and its own
  chart holds the CronJob. The `cmd` passes the `Store` and `DeleteData`, nothing of the
  handlers: no `account.Service`, no `CurrentIdentity`. govue starts no goroutine and no ticker.
  - A run claims the due accounts through `ClaimDeletions` in batches of 100 and ends when a
    claim returns no id it has not handled, so it exits with `0` and a nil error when nothing
    is due.
  - The run keeps a set of the ids it handled, so each id is handled once per run. A claim can
    return a failed id again when a long run outlasts the lease, and the run skips it. The
    failed account waits for the next run.
  - Per account it calls `DeleteData` and then `DeleteAccount`. The data goes first, so a
    failure leaves the account queued as the handle for a later run.
  - A failure is logged by type, the run goes on with the next account, and the returned error
    joins the failures, so the `cmd` can exit non zero.
  - Idempotent and safe when two runs overlap: the claim hides an account from the other run,
    `DeleteData` must tolerate a repeat, and `DeleteAccount` acts once.
  - The lease is `JobConfig.Lease`. Zero means `DefaultDeleteLease`, proposed as 15 minutes.
    A value below one minute, a negative one included, is refused, like a `DeleteGrace` below
    its minimum. A crashed run releases its accounts when the lease ends. Keep it below the
    cron interval, or a failed account waits for a second run.
- The deletion notice goes to the login the account had, read from the session identity before
  the request. It holds the revoke link, the due time and what was requested. It holds no other
  link and no data of the account. No mail follows the removal.
- The Vue form is `GovueDeleteForm`: a password field and a `GovueConfirmDialog` that names the
  consequence and the period before the request leaves. A wrong password shows the
  `invalid_credentials` text and a 429 names the wait from `retryAfter`. After a 200 the view
  emits `queued` and says the due time and that the mail holds the revoke link. The text is the
  same with `sessions_ended` false, since the site refuses every session of the account
  either way. A 401 is handled as for every other form of the view.
- Security considerations:
  - Re-authentication: a session alone does not queue a deletion. The current password goes
    through `VerifyPassword`, a wrong one answers 403 `invalid_credentials`, as for the
    password change, and the per account limit counts wrong attempts only.
  - No deletion via GET: both routes accept POST only and answer 405 to anything else, so no
    link, image, prefetch or mail scanner queues or revokes a deletion. The revoke page posts
    only after a click on its button, so a scanner that runs the page script does not cancel
    a deletion on load either.
  - CSRF: `delete` runs `net/http.CrossOriginProtection` and a strict JSON body, and sits
    behind the session bound `csrf.Protector` middleware. The form sends the token through
    `createClient`'s `csrfToken`. `delete/revoke` has no session, so it keeps the origin check
    and the per client limit, and a forged request needs the token.
  - Pending tokens: `Drop` removes the pending mail change of the account at the request,
    since that record holds the new address.
  - The new risk: the revoke token in a mailbox is the whole proof of the revocation. The harm
    is bounded: whoever holds it can keep the account and sign every session of it out. It
    cannot read or change anything. The ingress log and referrer notes of the mail change apply
    here too.
  - A thief with a session and the password can queue a deletion. The notice goes to the
    address, and the owner revokes within the period.
  - The app's own data: `AllowDelete` can refuse a deletion, and `DeleteData` removes the data
    when the period ends. `page.Store` reaches the account only.
  - The job: govue mounts no route that runs or speeds up a removal, so no request can force
    one. The run uses the site's own store credentials. A revoke acts only before the due time
    and a claim only after it, so a revoked account never loses its data.
  - Repeats: a repeated `POST delete` answers the 401 of a dead session, because
    `CurrentIdentity` refuses the session of a queued account. It sends no mail, spends no
    wrong password budget and holds one revoke token. Only a race of two concurrent requests
    answers 200 twice, with the first due time and one mail. A repeated revoke answers
    `token_invalid`.
  - Replicas: the revoke token and the queue state live in the site's store, so any replica
    revokes. The mail change token in `PendingStore` does not, if the site keeps `MemoryStore`.

### Login is blocked on every path

- `FindByLogin` is one of three ways to a session. The OIDC callback and the passkey login do
  not call it. The block holds only when all three treat a queued account as unknown:
  - password and TOTP: `account.Store.FindByLogin` answers `ErrNotFound` or an empty hash, which
    `account.Store` already allows
  - passkey: `passkey.Store.FindByUserHandle` answers `ErrNotFound`, which its contract already
    says for an account that must not log in
  - OIDC: the site's identity backend, which maps a verified subject to an account in its
    `StartSession`, finds no account for a queued one and refuses with the answer of an unknown
    subject
- A session that exists already is a fourth path, and it reaches more than the account page. The
  site runs its other routes behind its own session middleware, which `CurrentIdentity` does not
  cover. The refusal of a queued account therefore belongs in the site's session lookup, the
  one function that both the session middleware and `CurrentIdentity` call. It answers the same
  as for no session. That keeps a session left over from a failed `EndSessions` out of every
  route while the account is queued, and it makes a repeat of `POST delete` answer 401 before
  the password check. The site contract states it. govue cannot enforce it.
- The refusal lasts only while the account is queued. A revoke un-queues the account, so the
  revoke handler ends the sessions through `Service.EndSessions`, and a session that survived
  the deletion is not revived. See "Revocation".
- The site keeps one lookup of "may this account sign in" and all four paths call it. That is
  the one place of the contract. It also holds for `page.Store.SetLogin`.
- The page offers a check that pins it: `account/page/pagetest`, a suite like `accounttest`. The
  site hands it its `page.Config`, which the suite copies with a recording `mail.Sender`, a way
  to create an account with a known password, one lookup per sign in path and a function that
  makes a request with a valid session of an account. The suite:
  - queues the account through `Handlers.Delete`, with the session request made before
  - expects each sign in path and the old session request to be refused
  - repeats the request and expects 401, no second mail and no wrong password budget spent
  - takes the revoke link from the recorded notice and posts it through `Handlers.DeleteRevoke`
  - expects the old session request to stay refused, which pins that the revoke ended it, and
    expects each sign in path to work again
  - checks that `SetLogin` answers `page.ErrConflict` for a changed old login, a taken new login
    and a queued account, and never `page.ErrNotFound`
  - checks that a claim hides an account until the lease ends
  - skips the deletion cases for a config without `DeleteData`
- Existing sessions end at the request. A sign in that finished before the queue ended with the
  sessions, and none can start after it. A session that survives is refused by the site's
  session lookup until a revoke ends it.

### Password and rate limit

- The password change is the existing route. Its 403, its 400 `new_password` details and its
  409 `stale` stay. Nothing about a wrong password differs between accounts.
- The check tells right from wrong, so it needs a limit that the client address alone cannot
  give: a stolen session sits behind one address. The limit is per account id.
- One limiter, two keys:
  - the wrong password key: the password change, the mail change and the deletion all check the
    same secret, so one budget counts their wrong attempts. Three budgets would triple the
    guesses of a thief. The key comes from one exported function:
    `func WrongPasswordKey(id string) string` in `account`. It returns the hex SHA-256 of a
    domain separator and the account id, so the limiter holds no raw id.
    `account.Handlers.ChangePassword` and the two routes of `page` all call it, and a test in
    `page` pins that a wrong password on one route spends the budget of the others.
  - the mail request key: counts every mail change request of the account that passed the
    password check, so a thief who also holds the password cannot send mail in a loop. A wrong
    password spends the wrong password key, sends no mail and takes no token of this key. It is
    private to `page`, made the same way with a separate domain separator, so it never
    collides with the first key.
- One limiter has one rate. The mail request key therefore gets the same burst of five per
  fifteen minutes as the wrong password key, and a person who requests a sixth mail change
  within the window waits like a wrong password does. A site that wants another rate for mail
  has the `MailLimiter` and `MailboxLimiter` ceilings, which are separate limiters. The
  `MailLimiter` counts under `mail.CeilingKey`, so the limiter of `mail.NewCeiling` can be shared
  with `contact` and `optin`.
- Pattern from the `ratelimit` package doc: `Peek` before the derivation refuses an account
  over budget, and `Take` runs only after a wrong password. A right password spends nothing from
  the wrong password key.
- The default is a burst of five wrong attempts refilled over fifteen minutes.
  `page.DefaultAccountLimiter()` returns it. The per client limit stays in the site's chain too.
- The field is `account.HandlerConfig.AccountLimiter`, a `*ratelimit.Limiter`, next to the per
  client limit that the site mounts today. The site passes the same value to `page.Config` and to
  `account.HandlerConfig`, so the three routes share the budget.
- `POST password` changes in `account`: `account.Handlers.ChangePassword` takes the limiter, so
  `account` gains an import of `ratelimit`, which imports the standard library only. The change
  is additive: a nil limiter keeps today's behaviour, with no per account limit.
- A refused attempt answers 429 with `Retry-After`, no wrong password and no lost session.

### Sessions after a password change

- Unchanged: every session of the account ends, device sessions with them, the caller's too.
  The commit comes first, then `EndSessions`. The outcomes of `ChangePassword` stay. One rule
  for every session keeps today's handler as it is.
- The view emits `changed` after a 200 and says the person signs in again. It starts no session.
- The page ends no session after a mail change. It notifies the old address. A site whose
  session holds the login refreshes or ends its sessions in `Changed`.

### CSRF and bearer clients

- Every POST except `email/confirm` and `delete/revoke` runs
  `net/http.CrossOriginProtection` inside the handler, as `account.Handlers` does, and sits
  behind the site's session bound `csrf.Protector` middleware. The two routes keep the origin
  check only, see the security sections. The site mounts them outside the middleware, see
  "Interfaces and mounting".
- The Vue client sends the token through `createClient`'s `csrfToken`.
- The OIDC link is a browser redirect and needs a cookie session. A bearer client
  (`isBearerClient`) gets no link control, as `GovuePasskeyButton` gets no button.

### OIDC link

- `GET info` answers `oidc.enabled`, true only when the site passed the OIDC config, and
  `oidc.linked` for this account. It is not a build flag and not a page decision.
- The control renders nothing when disabled and shows the linked state instead of a button
  when linked. Without the identity list, that state is final.
- A link never matches or merges by the provider's mail address. The identity is the pair of
  issuer and subject: `OIDCLinks.Link(ctx, id, issuer, subject)` takes both, and the page passes
  `Provider.Issuer()`. `Linked(ctx, id)` needs no issuer, since the site holds one provider.
- `oidc.Login` gets one additive field, `Link bool` with the cookie name `lk` and `omitempty`.
  `POST oidc/link` sets it. A zero value means a sign in, so existing callers keep compiling and
  their cookies keep working. `Next` stays a path: a marker in it is a hack. The field holds no
  account id. A cookie value is not the owner of the link.
- `oidc.Handlers.Callback` hands `StartSession` no `Login`. The site's callback wrapper reads
  the login cookie through `LoginStore.ReadLoginCookie`, as wishlist does in
  `internal/auth/oidc.go`, and picks one of two `oidc.Handlers`. The request still carries the
  cookie for the handler's own read. The link handlers' `StartSession` finishes the link.
- The finish reads the account from the current session of the request, through
  `CurrentIdentity`, never from the cookie. No session means no link. The callback then calls
  `Link`. The session itself stays as it is, and no new session starts.
- A taken identity, no session and any provider failure end the same way: one generic answer
  with no cause. `Link` reporting false is the taken case.
- Landing: success goes to `OIDCConfig.Landing` with `?link=done`. Failure goes to the same path
  with `?link=failed`, through the link handlers' `OnError`. `GovueOidcLink` reads the value and
  shows a text from the catalogue. The value is not an identity and not a cause.

### Vue side

- `GovueAccountView` takes a `client`, calls `GET info` once and renders the sections.
  It shows a skeleton while loading and `GovueErrorState` on failure.
- `GovuePasswordForm`, `GovueEmailForm`, `GovueOidcLink`, `GovueDeleteForm` and
  `GovueEmailConfirm` are the sections. Each is usable alone, takes the `client` and a `path`
  override, and is hidden by a `false` flag of `info` or a prop.
- An account with `has_password` false sees no password form, no mail form and no deletion form.
  The server answers 403 `invalid_credentials` for them anyway, since no password can match. A
  short text says the account signs in through the provider. The OIDC section still shows.
- `GovueEmailConfirm` reads the token from the link and shows one `GovueButton`. The request
  leaves only after a click on it, never on load. It needs no session and is mounted on its own
  page, outside `GovueAccountView`.
- `GovueDeleteRevoke` is the same shape for `delete/revoke`: it reads the token from the link
  in the deletion notice, shows a button that cancels the deletion and posts only after the
  click. It says the deletion is cancelled after a 200 and that the person signs in again,
  since the revoke ends every session. With `sessions_ended` false it adds that the person
  changes the password to end any session that is left. No session, no `GovueAccountView`:
  login is blocked during the grace period.
- Both session-less pages remove the token from the address bar with `history.replaceState`
  after reading it, and keep it in a component variable in memory. A failed request can then
  be retried with the same button, although the address no longer holds the token. The token
  is never written to storage and never shown.
- The click is the point: a mail scanner that opens the link in a browser engine and runs the
  page script would otherwise confirm a mail change or cancel a deletion on load. A script
  that clicks every button is not covered, see the security section.
- They build on `GovueCard`, `GovueField`, `GovueInput`, `GovueButton`, `useForm` and
  `localizeError`. Texts go into `en.ts`, `de.ts` and `deFormal.ts` under `govue.account`.
  The server message is never shown, the code decides the text.
- Tests per control: visible and hidden, English and German, `light` and `dark` through
  `useTheme`. jsdom computes no contrast, so the token contrast test stays the colour check and
  the components use role tokens only.

### wishlist follow-up

- wishlist replaces `POST link`, the `oidc_enabled` field of its session answer and the
  `Next` marker with this block. Its `IdentityBackend` becomes the `OIDCLinks` adapter, and its
  callback wrapper reads `Login.Link` instead of the `Next` marker.
- wishlist has no mail change in the files read. It adds the six `page.Store` methods and a
  pending table. It writes its `DeleteData`, a small `cmd` that calls `RunDeletions`, and the
  CronJob in its own chart.
- wishlist has OIDC created accounts without a password. They see no password bound control.
- wishlist's sign in paths and its `CurrentIdentity` all call one "may sign in" lookup, which
  the new suite pins.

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
- Post the token when the confirm or revoke page loads. Dropped: a scanner that runs the page
  script would confirm a change or cancel a deletion. The page posts after a click.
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
- The revoke token in `PendingStore`. Dropped: the shipped store is memory only, so a restart
  or a second replica would kill the link while the deletion stays queued and login is blocked.
- A revoke token derived as an HMAC over the account id and the due time. Dropped: it needs a
  secret in the config and still needs a state to make it single use.
- Resend the notice on a second deletion request. Dropped: the store holds only the hash, so
  a resend needs a new token, which kills the link of the first mail. A repeat answers 401
  anyway, since a queued account has no valid session.
- Refuse a queued account's session in `CurrentIdentity` alone. Dropped: the rest of the site
  runs behind its own session middleware, so the refusal sits in the session lookup that both
  call. A revoke must also end the sessions, or a survivor is revived by the un-queue.
- `RunDeletions` as a method of the handlers. Dropped: the cron `cmd` would need a full
  `page.Config` with `Accounts` and `CurrentIdentity`, which a job never uses.
- One limiter budget per route. Dropped: three budgets triple the password guesses of a thief.

## Open questions

None. The owner answered every question on 2026-11-29.

## Related

- [govue](govue.md): "Local accounts", "Passkeys", "Waitlist with double opt-in", "Mail".
- [0001 Device token sessions](../adr/0001-device-token-sessions.md): the bearer and CSRF
  boundary that the link control respects.
