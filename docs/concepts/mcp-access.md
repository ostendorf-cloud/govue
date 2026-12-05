# MCP access and the account settings page

How an app lets a client reach its MCP endpoint, with a token or without one.

Status: the design was decided by the owner on 2026-12-01. The wording of the texts is still a
draft. The document is final once this pull request is merged.

## Problem

- `mcpauth` guards an MCP endpoint with a token. A token has an owner and an id, so the guard
  suits an app with user accounts and nobody else.
- A person has nowhere to mint a token. `mcpauth` has `Mint` and `Revoke` and no page.
- Each app builds that page alone. calbridge has its own `TokensView`, and wishlist plans one
  in issue 112. The one time secret rules and the texts then drift per app.
- An app without accounts has no way to use `mcpauth` at all. qarr hand rolled static tokens
  in a mounted file instead.
- A person who wants to connect a client finds no endpoint, no tool list, no scope list and
  no client configuration in the app.
- An agent calls faster and more often than a person, so a limit sized for a browser is too
  loose for an MCP endpoint.

## Goals

- Two modes are named: token mode for an app with accounts, anonymous mode for an app without.
- `mcpauth` states what the anonymous mode is, what limits it has and what it never allows.
- One shared Vue component shows the MCP details and mints and revokes tokens.
- The component follows the secret rules of this document and has a test for each.
- Every text exists in German, formal German and English. The component works in light and in
  dark mode.
- A client configuration example lives in one place, and a test pins it to the endpoint.
- Every app with an MCP endpoint, or a plan for one, has a named mode in this document.

## Non goals

- No MCP protocol in govue. An app keeps its server, its tools and its scope names.
- No implementation in this change. This document records the design and the decisions.
- No change to wishlist issue 103 or qarr issue 78 before this pull request is merged.
- No OAuth. The alternatives section says why.
- No page for an anonymous app. Its README documents the endpoint.
- No audit of anonymous calls per caller. There is no identity to audit.

## Approach

### Starting point

- Decision of the owner, 2026-12-01, during the review of wishlist pull request 109:
  - "An app with user accounts shows the MCP details in the account settings (endpoint, tools,
    scopes, how to connect a client) and lets the user mint a token there."
  - "An app without user accounts serves MCP without a token."

### Modes

| Mode | App | Credential | Identity | Revocation | Audit |
| --- | --- | --- | --- | --- | --- |
| Token | has accounts | bearer token from the account page | the owner | per token | per token |
| Anonymous | has no accounts | none | none | none | none |

- An app with data per owner always runs token mode. A shared endpoint cannot tell owners apart.
- An app with accounts and public data still runs token mode for every tool that is not public.
- Token mode is `mcpauth` as it stands. The guard rules in `mcpauth/AGENTS.md` do not change,
  except for the first byte look of decision 10.
- Every app caps the live tokens of one owner at 10 (decision 11).

### Anonymous mode

- It is new code. It lives in `mcpauth` (decision 2).
- The guard cannot be reused with a fixed fake owner, for two reasons.
  - `authenticate` in `mcpauth/middleware.go` demands a bearer secret of the right shape and a
    store hit. A request with no token always gets 401, whatever owner a store would invent.
  - A shared fake id gives every client one shared call budget through `Config.Calls`, which
    is keyed by `Token.ID`.
- It keeps the Origin rule: no Origin passes, a listed one passes, any other gets 403.
- The budget key is `clientip.Key`: an IPv4 address or an IPv6 /64.
- It carries two budgets, taken in this order on every request, because `ratelimit.Take`
  always spends:
  1. A budget per client key. An empty budget gives 429 with `Retry-After`.
  2. One global budget over all keys, so many addresses cannot use up one shared resource.
     ostendorf.tech does this for its mail ceiling of 50 an hour.
- The order matters. With the global budget first, one address over its own limit would still
  drain the global one.
- The global budget has a price. One busy client can empty it and starve every other client.
  The per key budget is what keeps that client in check.
- The token mode failure budget is spent only on a failure. Anonymous mode has no failure.
- Both budgets are required configuration with no default, like `FailedAttempts` today. So is
  `maxKeys`. This is decision 8.
- `ratelimit` evicts an arbitrary bucket when `maxKeys` is full. A flood of distinct keys can
  reset the budget of a heavy address.
- The budgets are per process. Several replicas multiply them.
- Proxy setting, decided 2026-12-02:
  - Without trusted proxies, `clientip` sees the proxy, so all clients share one key.
  - `clientip.NewResolver(nil)` trusts nothing, exactly like a nil `ClientIP` field. A nil
    check would force a line of code, not a decision.
  - A trusted prefix that is too wide lets a client forge `X-Forwarded-For` and pick its own
    key. That error is as bad as the first.
  - Decision: anonymous mode takes a non empty `TrustedProxies` list or `Direct`, which says the
    app faces its clients directly. Exactly one is required, and anything else is refused at
    startup. A `/0` prefix, an invalid prefix and a list whose prefixes together cover a whole
    address family are refused too.
- A budget counts calls, not work. A tool that takes a batch needs a cap on the batch.
  - Example: a batch of 20 codes at 60 calls a minute allows 1200 codes a minute.
- Limits of anonymous mode, stated plainly:
  - No revocation. The only off switch is to close the endpoint.
  - No audit per caller. A log line holds the route pattern and the status.
  - An address is not a person. A shared address is limited together.
  - A budget limits load. It does not stop a determined client with many addresses.

#### Guard rules

- These rules need no MCP parsing. The guard buffers the body once to apply the cap. Decision 10
  lets it look at the first byte of that body and nothing more. The deadline and the proxy
  setting were decided on 2026-12-02.
- Stateless, no stream: only `POST` passes. qarr (README, ADR 0005) and wishlist (ADR 0002)
  already run this way, and wishlist answers `GET` with 405.
- One body per request, read once.
- A body cap, set by the app with no default. The cap is per app: qarr uses 128 KiB and
  wishlist 64 KiB. Both answer 413 above it.
- A JSON-RPC array gets 400. The check is a look at the first byte after white space.
  - qarr and wishlist both do exactly this. An array runs every message in it, so one counted
    request would become many calls.
  - It holds in token mode too, where the array multiplies the `Config.Calls` budget.
- A deadline per call, set by the app, decided 2026-12-02. Neither app named one. A slow call
  holds a resource that the call budget does not count.
  - `AnonymousConfig.CallTimeout` is required and has no default.
  - It is applied as a context deadline on the request handed to the next handler. It is
    cooperative: a handler that ignores its context runs on, and the server write timeout stays
    the hard bound.
  - `http.TimeoutHandler` was rejected because it buffers the response and breaks a streaming one.

#### App rules

- These stay in the app and its SDK, because they need the MCP protocol:
  - A request that opens a stream. wishlist refuses `subscriptions/listen` with the SDK decoder
    (`internal/mcp/sdk.go`), because another JSON decoder could read another method.
  - Any other subscription.
  - A batch inside one tool call, such as qarr's `MaxCodes` of 20.

### What an anonymous endpoint may offer

- Read only tools by default.
- A tool that writes needs an ADR in the app that names the tool and its cost. It is never a
  default and never a govue default.
- A tool never reads or changes data of one owner in this mode.
- A tool that destroys what it reads is a write. burnlink `open` is one.
- A tool that sends mail or spends a shared quota is a write and needs its own budget.
- The web side of each app already shows where anonymous write exists:

| App | Anonymous write on the web side | Source |
| --- | --- | --- |
| burnlink | yes, `POST /api/v1/secrets` and `open` | `docs/concepts/burnlink.md` |
| ostendorf.tech | yes, contact form with proof of work | its web routes |
| ostendorf.dev | not yet, contact form planned with proof of work | `docs/concepts/ostendorf-dev.md` |
| wishlist | yes, guests reserve and comment | `AGENTS.md` (`GuestStore`) |
| qarr | no accounts. Creating codes is a compute call | `README.md` |
| more.ostendorf.link | no, read only `GET /contact.vcf` | its routes |
| simon-ostendorf.de | read only `/api/cv`. Contact form unverified | its routes |

- Anonymous write on the web side is no argument for it on MCP. An agent is faster than a
  person, and a form has proof of work that an MCP call does not.

### Apps and their mode

| App | Accounts | MCP today | Mode |
| --- | --- | --- | --- |
| wishlist | yes | built on an open branch, `POST /mcp`, ADR 0002 proposed | token. Issue 112 is the first consumer |
| calbridge | yes | on main, `cmd/calbridge-mcp`, own `TokensView` | token. Moves to the component after issue 112 |
| qarr | no | on main, `POST /api/v1/mcp`, static tokens file, ADR 0005 proposed | token, a named exception. Decision 1 |
| solobill | yes | planned in its concept, no code seen | token |
| cve-notifier | yes | no mention found | token if ever |
| burnlink | no (assumption) | no mention found | anonymous, read only, if ever |
| ostendorf.tech | no | no mention found | anonymous, read only, if ever |
| ostendorf.dev | no, concept says no login | no mention found | anonymous, read only, if ever |
| more.ostendorf.link | no | no mention found | anonymous, read only, if ever |
| simon-ostendorf.de | no | no mention found | anonymous, unverified |
| cv | none found | no mention found | anonymous, read only, unverified |
| audio-router, gitcd, release-me | no service | no mention found | not applicable (assumption) |
| eventory | unverified | main holds docs only. Unverified | unverified |

- "No mention found" means a search of the repository files. Tracker issues were not read.
- Plans in other worktrees were not searched.

### The shared component

- The name is a proposal: `GovueMcpAccess`. It lives in `web/src/components/` with the account
  components and follows their conventions for typed props, texts, tokens and tests.
- It breaks one convention on purpose. `GovueAccountView` and each section take a `client` and
  a path and make their own calls. This component takes no `client` and makes no request.
  - Reason: the routes, the token store and the scope rules differ per app. A shared route
    contract would force one shape on every app.
  - The cost: every app writes its own small handler for `mint` and `revoke`.
- It reaches the page through the `security` slot of `GovueAccountView`, a proposal. The slot
  exists, takes `info` and is documented for passkeys and the TOTP page. An app can also place
  the component below the view.
- Inputs:
  - `endpoint`: the absolute URL of the MCP endpoint. The app builds it from its public origin.
  - `tools`: name and one line description per tool, already in the page language.
  - `scopes`: name, label and description per scope, already in the page language.
  - `tokens`: id, name, scope, created, expires and revoked per token. This is the token status.
  - `maxTokens`: the token limit, named in the limit texts. Every app passes 10 (decision 11).
    The component never counts against it, see `limitReached`.
  - `limitReached`: set by the app when the owner holds as many tokens as the server counts. The
    server counts every token that is not revoked, an expired one included.
  - `lifetimes`: the lifetimes in days the app allows (decision 4).
  - `secret`: the one time secret, set by the app after a mint, otherwise empty (decision 3).
  - `headingLevel`: the heading level of the title, as on the account sections.
  - `busy`: `'mint'`, `'revoke'` or unset. The call of the app that is running.
  - `problem`: `'failed'`, `'rateLimited'`, `'tokenLimit'` or unset. The app maps its error to one
    of the three. `'tokenLimit'` is the 409 `token_limit` of a mint.
- Outputs:
  - `mint` with name, scope and lifetime.
  - `revoke` with the token id, after the confirm dialog.
  - `secret-hidden`, so the app drops the secret from its memory.
- Parts, from top to bottom, and the texts each one shows:
  - Heading `title`, then the paragraph `intro`.
  - Endpoint: `endpoint.label`, a read only field and the button `endpoint.copy`. After a click
    the status text `endpoint.copied` shows in a live region.
  - Tools and scopes: the headings `tools.title` and `scopes.title`, and the app's own lists.
  - Tokens: `tokens.title`. A row shows name, scope, `tokens.created`, `tokens.expires`, one
    status word `tokens.status.*` and the button `revoke.submit`. `tokens.empty` shows with no row.
    An expired token that is not revoked keeps the button, because it holds a slot.
  - Mint form: `mint.title` and the fields `mint.name`, `mint.scope` and `mint.lifetime`, the
    lifetime options as `mint.days`, and the button `mint.submit`.
    - With `busy` set to `'mint'` the form is disabled and `mint.busy` shows in a live region.
    - With `limitReached` set `mint.limit` replaces the form.
  - Secret panel, after a mint while `secret` is set: `secret.title`, the read only field, the
    warning `secret.warning` and the button `secret.copy`, then the status `secret.copied`.
    The button `secret.done` closes the panel and emits `secret-hidden`.
  - Revoke dialog: `revoke.dialogTitle`, `revoke.dialogMessage` and the button `revoke.confirm`.
    With `busy` set to `'revoke'` the row is disabled and `revoke.busy` shows in a live region.
  - Connect block: `connect.title`, `connect.intro`, the configuration block and the button
    `connect.copy`, then the status `connect.copied`.
  - Problem: `'failed'` shows `problem.failed`, `'rateLimited'` shows `problem.rateLimited` and
    `'tokenLimit'` shows `problem.tokenLimit`, or the slot `token-limit` when the app fills it.
    Each shows as an alert under the form or row that raised it.
  - Any copy button that cannot reach the clipboard shows `copyFailed` in its status. The text
    stays selectable.
- What stays in the app: the API calls, the tool list, the scope names and the store.
- The component makes no request itself. The app owns every call and every error.
- Secret rules:
  - The secret is never in a URL, in `localStorage` or `sessionStorage`, or in router state.
  - It lives in the memory of the page and ends with the page, a close and a route change.
  - It shows once, with a copy button and a warning that it will not show again.
  - The copy button announces the result in text, not only by colour.
  - The secret never goes into an error, a log, a title or a test snapshot.
- Revoke uses `GovueConfirmDialog`.
- Texts live under `govue.mcp` in `de.ts`, `en.ts` and `deFormal.ts`, listed in the next
  section. The existing tests fail on a missing key and on "du" in the formal catalogue.
- Tokens use role tokens only. Each state has a test in light and dark mode.
- Keyboard use is complete. Every control is a button or a field with a label. Touch targets are
  44px. Focus moves to the secret after a mint and back to the list after a revoke.
- Tests pin each visible and hidden state, as the account page tests do:
  - no tokens, some tokens, the limit reached, a busy call and a problem.
  - the secret shown, copied, hidden and a copy that failed with `copyFailed`.
  - each state in German, formal German and English.

### The texts of the component

- The wording is a draft for the owner to review, formal German included.
- Tool and scope names and descriptions come from the app, in the page language.
- "same" means the formal German equals the German with du.

| Key under `govue.mcp` | English | German (du) | Formal German |
| --- | --- | --- | --- |
| `title` | MCP access | MCP-Zugang | same |
| `intro` | Connect an AI client to your account over MCP. A token acts as you, so keep it private. | Verbinde einen KI-Client über MCP mit deinem Konto. Ein Token handelt als du, halte es also geheim. | Verbinden Sie einen KI-Client über MCP mit Ihrem Konto. Ein Token handelt als Sie, halten Sie es also geheim. |
| `endpoint.label` | Endpoint | Endpunkt | same |
| `endpoint.copy` | Copy endpoint | Endpunkt kopieren | same |
| `endpoint.copied` | Endpoint copied | Endpunkt kopiert | same |
| `tools.title` | Tools | Werkzeuge | same |
| `scopes.title` | Scopes | Berechtigungen | same |
| `tokens.title` | Tokens | Tokens | same |
| `tokens.empty` | No token yet. | Noch kein Token. | same |
| `tokens.created` | Created {date} | Erstellt am {date} | same |
| `tokens.expires` | Expires {date} | Läuft ab am {date} | same |
| `tokens.status.active` | Active | Aktiv | same |
| `tokens.status.expired` | Expired | Abgelaufen | same |
| `tokens.status.revoked` | Revoked | Widerrufen | same |
| `mint.title` | Create a token | Token erstellen | same |
| `mint.name` | Name | Name | same |
| `mint.scope` | Scope | Berechtigung | same |
| `mint.lifetime` | Lifetime | Gültigkeit | same |
| `mint.days` | one: 1 day, many: {n} days | one: 1 Tag, many: {n} Tage | same |
| `mint.submit` | Create token | Token erstellen | same |
| `mint.busy` | Creating the token | Das Token wird erstellt | same |
| `mint.limit` | You have reached the limit of {n} tokens. Revoke one to create another. | Du hast das Limit von {n} Tokens erreicht. Widerrufe eines, um ein weiteres zu erstellen. | Sie haben das Limit von {n} Tokens erreicht. Widerrufen Sie eines, um ein weiteres zu erstellen. |
| `secret.title` | Your new token | Dein neues Token | Ihr neues Token |
| `secret.warning` | Copy it now. It is shown once and cannot be read again. | Kopiere es jetzt. Es wird nur einmal angezeigt und lässt sich nicht erneut abrufen. | Kopieren Sie es jetzt. Es wird nur einmal angezeigt und lässt sich nicht erneut abrufen. |
| `secret.copy` | Copy token | Token kopieren | same |
| `secret.copied` | Token copied | Token kopiert | same |
| `copyFailed` | Copying failed. Select the text and copy it by hand. | Das Kopieren ist fehlgeschlagen. Markiere den Text und kopiere ihn von Hand. | Das Kopieren ist fehlgeschlagen. Markieren Sie den Text und kopieren Sie ihn von Hand. |
| `secret.done` | I have copied it | Ich habe es kopiert | same |
| `revoke.submit` | Revoke | Widerrufen | same |
| `revoke.dialogTitle` | Revoke this token? | Dieses Token widerrufen? | same |
| `revoke.dialogMessage` | Clients that use {name} stop working at once. This cannot be undone. | Clients, die {name} nutzen, funktionieren sofort nicht mehr. Das lässt sich nicht rückgängig machen. | same |
| `revoke.confirm` | Revoke token | Token widerrufen | same |
| `revoke.busy` | Revoking the token | Das Token wird widerrufen | same |
| `connect.title` | Connect a client | Client verbinden | same |
| `connect.intro` | Add this block to the client configuration and replace the placeholder with your token. | Füge diesen Block der Client-Konfiguration hinzu und ersetze den Platzhalter durch dein Token. | Fügen Sie diesen Block der Client-Konfiguration hinzu und ersetzen Sie den Platzhalter durch Ihr Token. |
| `connect.client` | Client | Client | same |
| `connect.envHint` | This block reads the token from the environment variable {name}. Set it to your token. | Dieser Block liest das Token aus der Umgebungsvariable {name}. Setze sie auf dein Token. | Dieser Block liest das Token aus der Umgebungsvariable {name}. Setzen Sie sie auf Ihr Token. |
| `connect.copy` | Copy configuration | Konfiguration kopieren | same |
| `connect.copied` | Configuration copied | Konfiguration kopiert | same |
| `problem.failed` | The request failed. Try again. | Die Anfrage ist fehlgeschlagen. Versuche es erneut. | Die Anfrage ist fehlgeschlagen. Versuchen Sie es erneut. |
| `problem.rateLimited` | Too many requests. Wait a moment and try again. | Zu viele Anfragen. Warte einen Moment und versuche es erneut. | Zu viele Anfragen. Warten Sie einen Moment und versuchen Sie es erneut. |
| `problem.tokenLimit` | The token was not created. You hold {n} tokens that are not revoked, expired ones included. Revoke one and try again. | Das Token wurde nicht erstellt. Du hast {n} Tokens, die nicht widerrufen sind, abgelaufene eingeschlossen. Widerrufe eines und versuche es erneut. | Das Token wurde nicht erstellt. Sie haben {n} Tokens, die nicht widerrufen sind, abgelaufene eingeschlossen. Widerrufen Sie eines und versuchen Sie es erneut. |

- `connect.intro` fits only a block that holds the placeholder inline, the command line one.
  The other three blocks read the token from `MCP_TOKEN`, so the component shows `connect.envHint`
  with the variable name above them. `connect.client` labels the selector of the client.
- The `problem.*` texts are generic fallbacks. Whether the account error mapping fits is for
  the component issue to check.

### The client configuration example

- One block per common client lives in one file of the component package.
- The block is generated from `endpoint`. It never holds the real secret, only a placeholder.
- Assumption: a generic block of this shape fits several clients.

```json
{
  "mcpServers": {
    "app-name": {
      "url": "https://app.example/mcp",
      "headers": { "Authorization": "Bearer <token>" }
    }
  }
}
```

- The field names differ between clients. The client configuration issue checks each against the
  current client documentation before it writes a block. This document does not claim a shape.
- A govue test pins that the block holds the `endpoint` prop unchanged.
- Each app tests that the endpoint it passes equals its Go route. That is the drift check, and
  only the app can make it.

## Alternatives

- Per app pages. This is the status quo.
  - It needs no coupling.
  - Dropped: the secret rules and the texts drift. calbridge already carries 311 lines for it.
- OAuth instead of a token.
  - It would let a client connect without a pasted secret.
  - Dropped for now: it needs an authorisation server and a consent page in every app.
  - calbridge lists it under "not yet" for the same reason.
  - A client that sends a header connects today. Revisit when a wanted client cannot.
- One shared anonymous token.
  - Dropped: a secret that every client knows is not a secret, and it hides that the endpoint
    is open.
  - Revoking it needs a redeploy, and it adds secret handling for no gain.
  - qarr's static token file is close to this. See decision 1.
- Anonymous mode through a fake owner in the existing guard.
  - Dropped: `authenticate` demands a bearer secret and a store hit, so a request with no token
    always gets 401.
  - A shared id would also mean one shared call budget for every client.

## Decisions

The owner decided all questions of the review on 2026-12-01. Each entry has the answer and the
reason.

- Decision 1, qarr: it keeps its tokens as a named exception that its ADR 0005 owns.
  - The decision frame says anonymous for an app without accounts. qarr has no accounts, yet it
    runs static tokens and an API that needs a key.
  - Reason: the HTTP API stays closed without a key, and an open MCP route would bypass that.
  - Unverified: why qarr closed its API.
- Decision 2, location: anonymous mode lives in `mcpauth`.
  - Reason: the Origin rule and the budgets are shared code.
- Decision 3, secret: the component takes the secret as a prop.
  - Reason: emits return nothing, and govue components use typed props.
- Decision 4, lifetimes: the app passes the list of lifetimes, and the component picks the
  middle one.
  - Reason: the allowed range differs per app. calbridge allows 1 to 365 days.
- Decision 5, example block: it never shows the real secret, only a placeholder.
  - Reason: a copied block never carries a live secret.
- Decision 6, calbridge: it moves to the component after wishlist issue 112 has used it.
  - Reason: one component keeps the secret rules and texts from drifting.
- Decision 7, public page: an anonymous app gets no public page.
  - Reason: its README documents the endpoint, and the component would need a mode flag.
- Decision 8, budgets: anonymous mode has no default budgets.
  - Reason: the operator must choose, as with `FailedAttempts`.
- Decision 9, wishlist: it moves to several live tokens, so the component has no replace mode.
  - Reason: `maxTokens` then covers every app with one rule.
  - wishlist ADR 0002 says "An owner has one live token". That line and the code of wishlist
    pull request 109 change. This is a consequence for wishlist, not a decision of this
    document. ADR 0002 itself names the cost of one token: two clients share one secret.
- Decision 10, body look: `mcpauth` may buffer the body under the app's cap and look at its
  first byte to refuse a JSON-RPC array, and never parses the JSON.
  - The scope line in `mcpauth/AGENTS.md` ("No MCP protocol") gains one sentence for the body
    cap and the first byte. The same follow-up adds the array check to token mode.
  - Reason: qarr (`oneMessage`) and wishlist (`internal/mcp/sdk.go`) already carry the same few
    lines, and the array risk holds in token mode as well.
  - Stream and subscription refusals stay in the app.
- Decision 11, token limit: every app uses a limit of 10 live tokens per owner.
  - It was not an open question. The owner added it on 2026-12-01.
  - calbridge holds up to 25 today. It moves to 10 with its move to the component. That is a
    change for calbridge, so it goes on the calbridge follow-up.

## Related

- [govue](govue.md): "MCP endpoint guard" and the open question "Whether `mcpauth` skips the
  store lookup when the failure budget of an address is empty" (decided 2026-12-01, not
  relevant here because anonymous mode has no lookup).
- [Account page](account-page.md): the page the component sits beside.

## Follow-up issues

- Anonymous mode in `mcpauth`.
  - Goal: a guard for an endpoint with no token, with the Origin rule, the two budgets, the body
    cap, the first byte look of decision 10 and the other rules of "Guard rules".
  - Acceptance: tests show 429 on an empty budget, a refused array, a body over the cap and a
    refused resolver with no trusted proxy and no direct flag.
  - Acceptance: the scope line of `mcpauth/AGENTS.md` gains one sentence. The guard reads the
    first byte of the body to refuse an array and never parses the JSON.
- Client configuration blocks.
  - Goal: one file with a block per common client, checked against current client docs.
  - Acceptance: a test shows that each block holds the endpoint unchanged.
- `GovueMcpAccess` component.
  - Goal: the shared component with the inputs and outputs of this document, without a replace
    mode.
  - Acceptance: tests pin every state in light, dark, German, formal German and English.
- Secret handling tests for the component.
  - Goal: prove the one time secret rules.
  - Acceptance: a test shows no secret in the URL, storage or router state after a mint.
- Concept update after acceptance.
  - Goal: move the settled parts into "MCP endpoint guard" and the package rules.
  - Acceptance: `mcpauth/AGENTS.md` names the anonymous mode and its tool policy.
- Consumer follow-ups outside govue, one issue each.
  - wishlist: several live tokens, with a limit of 10.
    - Goal: change ADR 0002 ("An owner has one live token"), the code of pull request 109 and
      issue 112, which uses the component.
    - Acceptance: a mint no longer revokes the live token, and the 11th live token is refused.
  - qarr: a named exception.
    - Goal: record decision 1 in ADR 0005.
    - Acceptance: the ADR names the tokens as an exception to the anonymous mode and says why.
  - calbridge: limit of 10 and the move to the component. The owner deferred calbridge.
    - Goal: replace `TokensView` with the component, after wishlist issue 112 has used it.
    - Acceptance: the limit drops from 25 to 10 live tokens, a change for calbridge, and the
      component passes every state test with calbridge's data.
