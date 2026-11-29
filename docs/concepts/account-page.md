# Account page

The design of the account page building block, issue 301. The owner decides the open questions
before any code is written.

## Problem

- Every site with local users needs a page where a signed in user sees the login, changes the
  password, changes the mail address and links an OIDC identity.
- govue has the password change route (`account.Handlers.ChangePassword`) but no Vue form for it.
- govue has no mail change and no way to link an identity to a signed in account.
- wishlist built the link flow itself (`internal/auth/oidc.go`) and waits for this block in
  its issue 100. The next site with local users would build all of it again.
- The website rule forbids that: nothing govue provides is built in a site. Two copies of a
  password check or a mail confirmation drift apart, and that is where the bugs are.

## Goals

- One Vue view shows the login and three controls: password change, mail change, OIDC link.
- Each control is visible only when the site enables it, and the server decides.
- The Go side is a set of routes over interfaces the site implements. govue owns no schema.
- Every change carries CSRF protection.
- A wrong current password has one answer, whatever the account.
- The password check is rate limited per account.
- A mail change takes effect only after the new address confirmed it.
- Tests pin the visible and the hidden state of every control, in light and dark mode, in
  German and English.
- The module README documents the block and carries an example.
- wishlist drops its own link code for the block in a follow-up pull request.

## Non goals

- Account deletion. Which data goes with an account is the site's decision.
- Unlinking an OIDC identity.
- Registration and login pages. `GovueSignupForm` and `GovueLoginForm` stay as they are.
- Passkey management and TOTP re-enrolment. The view leaves a slot for them.
- Any mail text. The site writes every word, as with `optin`.
- A new store schema. The site keeps its tables.

## Approach

### What govue has today

- `account`: `Service.ChangePassword`, `Handlers.ChangePassword`, `Store` with six methods,
  `Identity{ID, Login}`. A wrong current password is 403 `invalid_credentials`. A change ends
  every session, the caller's too, through `ServiceConfig.EndSessions`.
- `account.Store` has no method that changes a login. It is pinned by tests on purpose.
- `account.Service` has no password only check. `Login` and `ConfirmTOTP` need a code.
- `oidc`: `Provider.AuthCodeURL`, `NewLogin`, `Handlers.Callback` with a `StartSession`
  callback. It has no link mode. wishlist tells a link from a sign in by a marker in `Login.Next`.
- `mail`: `Sender`, `Message`, `MailboxKey`. `optin` is the pattern for a confirmation token,
  a memory store, a goroutine that sends after the answer and no enumeration.
- `ratelimit.Limiter` has `Take` and `Peek`. `csrf.Protector` is session bound middleware.
- Vue: `GovueCard`, `GovueField`, `GovueInput`, `GovueButton`, `useForm`, `createClient` with
  `csrfToken`, `isBearerClient`, `localizeError` and the `govue.account` catalogue keys.
- govue has no route that reports the signed in login or which features a site enabled.

### Go side: a sub package `account/page`

- A sub package, like `session/devicehttp`, so `account` keeps its imports (`api`, `logging`).
  The name is open, see the questions.
- Routes, all JSON, mounted by the site under its account prefix:

| Route | Does |
| --- | --- |
| `GET info` | Answers `login`, `password`, `email` and `oidc: {enabled, linked}` |
| `POST password` | The existing `account.Handlers.ChangePassword`, unchanged |
| `POST email` | Starts a mail change, always 202 |
| `POST email/confirm` | Takes the token from the mail link, changes the login |
| `POST oidc/link` | Answers `{"redirect": provider url}` for a signed in account |

- The finish of a link is the site's OIDC callback, an `oidc.Handlers` value whose
  `StartSession` links the identity instead of starting a session. wishlist does this today.
- The site implements:
  - `account.Store` as now, for the user store.
  - `page.Store`, two methods: `LoginTaken(ctx, login)` and
    `SetLogin(ctx, id, oldLogin, newLogin)`, a compare and set like `SetPasswordHash`.
  - `page.PendingStore`, two methods: `Put` and `Take`, with a `MemoryStore` shipped. No SQL
    store, as with `optin`: the package doc has the schema.
  - `mail.Sender` and two text functions, the confirmation mail and the notice mail.
  - `CurrentIdentity`, the callback `account.HandlerConfig` already takes.
  - For OIDC: a `*oidc.Provider`, an `oidc.LoginStore` (`*session.Codec` fits) and
    `OIDCLinks` with `Linked(ctx, id)` and `Link(ctx, id, subject)`.
- Normalising a login stays the site's: `Config.Normalize` runs before every lookup and write.
- A control is enabled by its interface being set. No `PendingStore` or `Sender` means no mail
  change, no `OIDCLinks` means no link control. `info` reports what is mounted.
- New in `account`: `Service.VerifyPassword(ctx, id, password)`. One Argon2id derivation, the
  same work for an unknown account, and `ErrInvalidCredentials` for every refusal.
  `ErrHashingBusy` and a store failure stay their own errors. The mail change needs it.

### Mail change

- `POST email` takes `current_password` and `new_email`. The order: method, origin, strict body,
  session, account limit, password check, address check, global ceiling, token, answer.
- It answers 202 with an equal body for a free address, a taken one, the current one and a
  refused resend. A taken address gets the notice mail instead of the confirmation. The mail is
  sent after the answer, in a goroutine, so SMTP time never shows.
- The wrong password answers 403 `invalid_credentials`, the same code and body as the password
  change.
- Token: 32 random bytes from `crypto/rand`, base64url in the link query. Only SHA-256 over a
  domain separator and the token is stored, with the account id, the old and the new login.
- Single use: `Take` deletes and returns in one step. It expires after one hour. One pending
  change per account: a new request replaces the old one, so only the newest link works.
- Bound to the user: `Take(ctx, hash, accountID, now)` returns the record only when the
  account matches. A token used while signed in as another account fails and stays valid.
- Confirm is a POST from the page, never a GET of the link, so a mail scanner does not confirm.
  Every unknown, expired, used or foreign token answers one code, `token_invalid`.
- `SetLogin` compares the old login. A login that changed meanwhile or was taken in between
  answers `token_invalid` too. After the change the site's `Changed` callback refreshes the
  session data, and the old address gets the notice mail.
- Mail bombing: the per account limit, a per mailbox limit through `mail.MailboxKey`, and a global
  hourly ceiling that is never refunded, as in `contact` and `optin`.

### Password and rate limit

- The password change is the existing route. Its 403, its 400 `new_password` details and its
  409 `stale` stay. Nothing about a wrong password differs between accounts.
- The check tells right from wrong, so it needs a limit that the client address alone cannot
  give: a stolen session sits behind one address. The limit is per account id.
- Pattern from the `ratelimit` package doc: `Peek` before the derivation refuses an account
  over budget, and `Take` runs only after a wrong password. A right password spends nothing.
- The default is a burst of five wrong attempts refilled over fifteen minutes, shared by the
  password change and the mail change. The per client limit stays in the site's chain too.
- The `account` password route gets an optional per account hook for this. Today it has none,
  the example limits by client address only.
- A refused attempt answers 429 with `Retry-After`, no wrong password and no lost session.

### Sessions after a password change

- Unchanged: every session of the account ends, device sessions with them, the caller's too.
  The commit comes first, then `EndSessions`. The outcomes of `ChangePassword` stay.
- The view emits `changed` after a 200 and says the person signs in again. It starts no session.
- A mail change ends no session. It notifies the old address.

### CSRF and bearer clients

- Every POST runs `net/http.CrossOriginProtection` inside the handler, as `account.Handlers`
  does, and sits behind the site's session bound `csrf.Protector` middleware.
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

### Vue side

- `GovueAccountView` takes a `client`, calls `GET info` once and renders the sections.
  It shows a skeleton while loading and `GovueErrorState` on failure.
- `GovuePasswordForm`, `GovueEmailForm`, `GovueOidcLink` and `GovueEmailConfirm` are the
  sections. Each is usable alone, takes the `client` and a `path` override, and is hidden by a
  `false` flag of `info` or a prop.
- They build on `GovueCard`, `GovueField`, `GovueInput`, `GovueButton`, `useForm` and
  `localizeError`. Texts go into `en.ts`, `de.ts` and `deFormal.ts` under `govue.account`.
  The server message is never shown, the code decides the text.
- Tests per control: visible and hidden, English and German, `light` and `dark` through
  `useTheme`. jsdom computes no contrast, so the token contrast test stays the colour check and
  the components use role tokens only.

### wishlist follow-up

- wishlist replaces `POST link`, the `oidc_enabled` field of its session answer and the
  `Next` marker with this block. Its `IdentityBackend` becomes the `OIDCLinks` adapter.
- wishlist has no mail change in the files read. It adds the two `page.Store` methods and a
  pending table.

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
- A separate login and mail address, both editable. Dropped for now: the store holds one
  `Login`, and most sites use the address as the login.

## Open questions

- Is the mail address the login? Recommend yes: `Record.Login` is usually the address and
  wishlist does it, so a site whose login is no address leaves the mail control off.
- Package name `account/page`? Recommend yes: it keeps `account` free of mail and tokens, as
  `session/devicehttp` keeps `session` free of `api`.
- How does the callback tell a link from a sign in? Recommend an additive field on
  `oidc.Login` set only by the link handler: `Next` is a path and a marker in it is a hack.
- Does the mail change need the TOTP code too? Recommend no: it matches the password change,
  which asks for the password only. The owner weighs the takeover risk.
- Does the confirm route need a session? Recommend yes: the token then proves the mailbox and
  the account together, and the link of another person's mail is useless to a stranger.
- Token life of one hour? Recommend yes: the person is at the page, and `optin`'s 48 hours is
  for a mail that may wait in a queue.
- Is the notice mail to the old address required? Recommend yes, a config error without it: it
  is the only signal a takeover leaves.
- Is the per account limit on by default and a field on `account.HandlerConfig`? Recommend
  optional field there, on in the page package: it changes no existing consumer.
- Should the caller stay signed in after a password change? Recommend no: it keeps today's
  handler and one rule, every session ends.
- Account deletion? Recommend a separate issue: the data that goes is the site's.

## Related

- [govue](govue.md): "Local accounts", "Passkeys", "Waitlist with double opt-in", "Mail".
- [0001 Device token sessions](../adr/0001-device-token-sessions.md): the bearer and CSRF
  boundary that the link control respects.
