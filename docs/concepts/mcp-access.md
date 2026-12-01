# MCP access and the account settings page

How an app lets a client reach its MCP endpoint, with a token or without one.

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
- Decision of the owner, 2026-12-01, during the review of wishlist pull request 109:
  - "An app with user accounts shows the MCP details in the account settings (endpoint, tools,
    scopes, how to connect a client) and lets the user mint a token there."
  - "An app without user accounts serves MCP without a token."

## Goals

- Two modes are named: token mode for an app with accounts, anonymous mode for an app without.
- `mcpauth` states what the anonymous mode is, what limits it has and what it never allows.
- One shared Vue component shows the MCP details and mints and revokes tokens.
- The component follows the secret rules of this document and has a test for each.
- Every text exists in German, formal German and English, in light and in dark mode.
- A client configuration example lives in one place, and a test pins it to the endpoint.
- Every app with an MCP endpoint, or a plan for one, has a named mode in this document.

## Non goals

- No MCP protocol in govue. An app keeps its server, its tools and its scope names.
- No implementation in this change. This document is for review first.
- No change to wishlist issue 103 or qarr issue 78 before the owner accepts it.
- No OAuth. The alternatives section says why.
- No page for an anonymous app. Its README documents the endpoint.
- No audit of anonymous calls per caller. There is no identity to audit.

## Approach

### Modes

| Mode | App | Credential | Identity | Revocation | Audit |
| --- | --- | --- | --- | --- | --- |
| Token | has accounts | bearer token from the account page | the owner | per token | per token |
| Anonymous | has no accounts | none | none | none | none |

- An app with data per owner always runs token mode. A shared endpoint cannot tell owners apart.
- An app with accounts and public data still runs token mode for every tool that is not public.
- Token mode is `mcpauth` as it stands. The guard rules in `mcpauth/AGENTS.md` do not change.

### Anonymous mode

- It is new code in `mcpauth`, or in a package next to it. The first follow-up issue decides.
- The guard cannot be reused with a fixed fake owner. It refuses a stored token with no id or
  owner, and `Audit` refuses one too.
- A fake owner would also give every client one shared per token call budget.
- It keeps the Origin rule: no Origin passes, a listed one passes, any other gets 403.
- It carries a request budget per client address, spent on every request.
  - The token mode failure budget is spent only on a failure. Anonymous mode has no failure.
  - An empty budget gives 429 with `Retry-After`.
- It carries one global budget over all addresses, so many addresses cannot use up one shared
  resource. ostendorf.tech does this for its mail ceiling of 50 an hour.
- The budgets are required configuration with no default, like `FailedAttempts` today.
- Without trusted proxies, `clientip` sees the proxy. All clients then share one budget.
  Anonymous mode refuses a nil `ClientIP` at startup, so the operator must decide.
- The budgets are per process. Several replicas multiply them.
- A budget counts calls, not work. A tool that takes a batch needs a cap on the batch.
  - Example: a batch of 20 codes at 60 calls a minute allows 1200 codes a minute.
- Limits of anonymous mode, stated plainly:
  - No revocation. The only off switch is to close the endpoint.
  - No audit per caller. A log line holds the route pattern and the status.
  - An address is not a person. A shared address is limited together.
  - A budget limits load. It does not stop a determined client with many addresses.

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
| calbridge | yes | on main, `cmd/calbridge-mcp`, own `TokensView` | token. May move to the component |
| qarr | no | on main, `POST /api/v1/mcp`, static tokens file, ADR 0005 proposed | conflicts with the decision. Question 1 |
| solobill | yes | planned in its concept, no code seen | token |
| cve-notifier | yes | no mention found | token if ever |
| burnlink | no (assumption) | no mention found | anonymous, read only, if ever |
| ostendorf.tech | no | no mention found | anonymous, read only, if ever |
| more.ostendorf.link | no | no mention found | anonymous, read only, if ever |
| simon-ostendorf.de | no | no mention found | anonymous, unverified |
| cv | none found | no mention found | anonymous, read only, unverified |
| audio-router, gitcd, release-me | no service | no mention found | not applicable (assumption) |
| eventory | unverified | main holds docs only. Unverified | unverified |

- "No mention found" means a search of the repository files. Tracker issues were not read.
- Plans in other worktrees were not searched.

### The shared component

- The name is a proposal: `GovueMcpAccess`. It lives in `web/src/components/` with the account
  components, takes the account page conventions and sits beside `GovueAccountView`.
- Inputs:
  - `endpoint`: the absolute URL of the MCP endpoint. The app builds it from its public origin.
  - `tools`: name and one line description per tool, already in the page language.
  - `scopes`: name, label and description per scope, already in the page language.
  - `tokens`: id, name, scope, created, expires and revoked per token. This is the token status.
  - `maxTokens`: the live token limit. wishlist holds one per owner, calbridge up to 25.
  - `lifetimes`: the lifetimes in days the app allows.
  - `secret`: the one time secret, set by the app after a mint, otherwise empty.
  - `busy` and `problem`: the state of the app's call, shown in the component.
- Outputs:
  - `mint` with name, scope and lifetime.
  - `revoke` with the token id, after the confirm dialog.
  - `secret-hidden`, so the app drops the secret from its memory.
- What stays in the app: the API calls, the tool list, the scope names and the store.
- The component makes no request itself. The app owns every call and every error.
- Secret rules:
  - The secret is never in a URL, in `localStorage` or `sessionStorage`, or in router state.
  - It lives in the memory of the page and ends with the page, a close and a route change.
  - It shows once, with a copy button and a warning that it will not show again.
  - The copy button announces the result in text, not only by colour.
  - The secret never goes into an error, a log, a title or a test snapshot.
- Revoke uses `GovueConfirmDialog`.
- Texts live under `govue.mcp` in `de.ts`, `en.ts` and `deFormal.ts`. The existing tests fail on
  a missing key and on "du" in the formal catalogue.
- Tokens use role tokens only. Each state has a test in light and dark mode.
- Keyboard use is complete. Every control is a button or a field with a label. Touch targets are
  44px. Focus moves to the secret after a mint and back to the list after a revoke.
- Tests pin each visible and hidden state, as the account page tests do:
  - no tokens, some tokens, the limit reached, a busy call and a problem.
  - the secret shown, copied and hidden.
  - each state in German, formal German and English.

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
  - qarr's static token file is close to this. See question 1.
- Anonymous mode through a fake owner in the existing guard.
  - Dropped: the guard and `Audit` refuse a token with no owner, and one shared id means one
    shared call budget for every client.

## Open questions

- Question 1: qarr has no accounts, yet it runs static tokens and an API that needs a key.
  - The decision says anonymous. The qarr ADR 0005 says token. They conflict.
  - Recommendation: keep qarr on its tokens for now, as a named exception that qarr's ADR owns.
  - Reason: the HTTP API stays closed without a key, and an open MCP route would bypass that.
  - The owner decides. I do not know why qarr closed its API. That is unverified.
- Question 2: does anonymous mode live in `mcpauth` or in a new package?
  - Recommendation: in `mcpauth`. The Origin rule and the budgets are shared code.
- Question 3: does the component take the secret as a prop, or does `mint` return a promise?
  - Recommendation: a prop. Emits return nothing, and govue components use typed props.
- Question 4: which lifetimes does the component offer?
  - Recommendation: the app passes a list, the component picks the middle one. calbridge allows
    1 to 365 days.
- Question 5: does the example block show the real secret after a mint?
  - Recommendation: no. A placeholder only, so a copied block never carries a live secret.
- Question 6: does calbridge move to the component?
  - Recommendation: yes, after wishlist issue 112 has used it. The component must then support
    a list of up to 25 tokens.
- Question 7: does an anonymous app get a public page with the endpoint and the tools?
  - Recommendation: no. Its README documents it. The component needs a mode flag otherwise.
- Question 8: does `mcpauth` set default budgets for anonymous mode?
  - Recommendation: no default. The operator must choose, as with `FailedAttempts`.

## Related

- [govue](govue.md): "MCP endpoint guard", "Peek before lookup in mcpauth" (decided 2026-11-30,
  not relevant here because anonymous mode has no lookup).
- [Account page](account-page.md): the page the component sits beside.

## Follow-up issues

- Anonymous mode in `mcpauth`.
  - Goal: a guard for an endpoint with no token, with the Origin rule and the two budgets.
  - Acceptance: a test shows 429 on an empty budget and a refused nil `ClientIP`.
- Client configuration blocks.
  - Goal: one file with a block per common client, checked against current client docs.
  - Acceptance: a test shows that each block holds the endpoint unchanged.
- `GovueMcpAccess` component.
  - Goal: the shared component with the inputs and outputs of this document.
  - Acceptance: tests pin every state in light, dark, German, formal German and English.
- Secret handling tests for the component.
  - Goal: prove the one time secret rules.
  - Acceptance: a test shows no secret in the URL, storage or router state after a mint.
- Concept update after acceptance.
  - Goal: move the settled parts into "MCP endpoint guard" and the package rules.
  - Acceptance: `mcpauth/AGENTS.md` names the anonymous mode and its tool policy.
- Consumer follow-ups outside govue.
  - wishlist 112 uses the component.
  - qarr records the decision of question 1 in its ADR 0005.
  - calbridge moves to the component, if question 6 is yes.
