# govue

A library for web applications with a Go backend and a Vue frontend.

## What it does

Two halves, one repository, one version:

- A Go module with the HTTP server layer an application needs and should not write again:
  timeouts, graceful shutdown, security response headers and a content security policy, liveness
  and readiness endpoints, environment configuration, structured logging, sessions, OIDC login,
  CSRF protection, rate limiting, the client IP behind a proxy, Prometheus metrics, local
  accounts with TOTP (`account`), and the server half of native apps: device token sessions
  (`session`, `session/devicehttp`), the app origin list and its CORS handler
  (`middleware.AppOrigins`, `middleware.AppCORS`) and the app association files (`appassoc`),
  and the PostgreSQL connection with migrations and readiness (`database`, the one package that
  imports pgx).
  The server half of an account page for a signed in account, with each control switched on by
  its config field and refused at startup when a field it needs is missing (`account/page`, see
  [Account page](docs/concepts/account-page.md)). The mail change has two routes, `Email` behind
  the session and the CSRF protector and `EmailConfirm` outside `csrf.Protector`, because the
  link in the mail opens without a session. The OIDC link has `OIDCLink` for the start and
  `OIDCLinkHandlers` for the finish behind the site's callback. The deletion has `Delete` and
  `DeleteRevoke` with a grace period, and `RunDeletions` for the site's own CronJob.
  `example/` shows all four.
  Page views are counted on the server and sent to Umami, with no cookie and no script
  (`analytics`, see [Analytics](docs/concepts/govue.md#analytics)).
  Plain text mail goes out over SMTP submission with STARTTLS required and a message builder
  that refuses header injection (`mail`, see [Mail](docs/concepts/govue.md#mail)).
  A stateless contact form sends one plain text mail per submission, with no cookie and no
  session (`contact`, see [Contact form](docs/concepts/govue.md#contact-form)). The labels of
  its default mail body follow the page language, English and German built in.
  Signed, single use proof of work challenges that slow bots down, with no cookie and nothing
  stored about a visitor (`pow`).
  The guard in front of an MCP endpoint: API tokens stored as a hash, the Origin check, a
  failure budget per client address and a limit on calls per token, and an audit hook (`mcpauth`,
  see
  [MCP endpoint guard](#mcp-endpoint-guard)).
  Every package is importable on its own.
- A Vue package with components and a design token contract, so an application themes itself by
  filling that contract instead of inventing a palette. It carries the account forms
  (`GovueLoginForm`, `GovueSignupForm`, `GovueTotpEnrolment`), the contact form
  (`GovueContactForm`, with a proof of work solver in a worker), the passkey button
  (`GovuePasskeyButton`, `usePasskey`, `isBearerClient`), the account view of a signed in
  account (`GovueAccountView`, see [The account view](#the-account-view)) and the bearer client
  of a native app (`createClient({ auth: { mode: 'bearer' } })`).

It is a library, not a framework, and the difference is the direction of the calls. A framework
owns `main` and calls the application at the lifecycle points it defines. The application
registers its handlers into the framework's router and its middleware into the framework's
pipeline. Every call here runs the other way. The application's `main` calls `httpserver.Run`.
The application builds the `http.ServeMux`, registers its own routes, and fixes the order the
middleware wraps in. Sessions, OIDC, CSRF, rate limiting, security headers and metrics are
framework-shaped features, but each one ships as a piece the application calls, not as a slot
the application registers into. Nothing in this module runs that the application did not call
itself.

The design and the reasoning behind it are in [docs/concepts/govue.md](docs/concepts/govue.md).
A native app, such as a Capacitor app, signs in with a device token. The order of the steps to
enable that is the section
[Enabling app mode](docs/concepts/govue.md#enabling-app-mode) in the same document, and
[docs/adr/0001-device-token-sessions.md](docs/adr/0001-device-token-sessions.md) holds the
decision.

## Install

The Go packages:

```sh
go get github.com/ostendorf-cloud/govue
```

The Vue package is consumed as a pnpm git dependency pinned to a release tag, not from npm:

```sh
pnpm add "ostendorf-cloud/govue#v0.1.0&path:/web"
```

The ref before the `&` is the tag, `path:` is the subdirectory the package lives in. Quote the
whole argument, the shell would eat the `&`.

Prerequisites: Go as pinned in [go.mod](go.mod), Node and pnpm as pinned in
[mise.toml](mise.toml).

## Use

Every Go package is importable on its own. `httpserver` is the entry point most applications
reach for first, since it is what actually listens:

```go
package main

import (
    "context"
    "log/slog"
    "net/http"
    "os"

    "github.com/ostendorf-cloud/govue/httpserver"
)

func main() {
    logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
    mux := http.NewServeMux()
    mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
        w.WriteHeader(http.StatusOK)
    })

    err := httpserver.Run(context.Background(), httpserver.Config{
        Addr:    ":8080",
        Handler: mux,
        Logger:  logger,
    })
    if err != nil {
        logger.Error("server stopped", "error", err)
        os.Exit(1)
    }
}
```

`httpserver.Run` applies the documented timeout, header size and shutdown defaults to any field
left zero, and shuts down gracefully on a cancelled context: it waits `DrainDelay`, stops
accepting new connections, and lets requests already in flight finish within `ShutdownTimeout`.

The middleware chain this snippet leaves out lives in [example/](example/), the compiled and
tested reference for the order every package expects.

The Vue half carries the design token contract and the theming. An app imports the base
stylesheet and at most one theme, and points Tailwind at this package's sources, because Tailwind
does not scan dependencies on its own:

```css
@import '@ostendorf-cloud/govue/styles.css';
@import '@ostendorf-cloud/govue/themes/sample.css';

@source "../node_modules/@ostendorf-cloud/govue/src";
```

`base.css` registers every role token with a neutral default, so an app that imports no theme
still gets a readable page. A theme overrides those tokens under `:root[data-theme='<name>']`,
with light and dark in one `light-dark()` declaration per token. `sample` and `sample-contrast`
are generic examples; a real brand's theme is authored in that brand's own repository against the
same contract and is never committed here.

`useTheme` writes the two attributes the stylesheets switch on: `data-theme` picks the palette,
`data-mode` pins light or dark. The mode has three states, and the third is the absence of the
attribute, which hands the decision back to the operating system:

```ts
import { useTheme } from '@ostendorf-cloud/govue'

const { theme, mode, resolvedMode, setTheme, setMode, cycleMode } = useTheme({ theme: 'sample' })
```

The choice is persisted, so it survives a reload, and it wins over the system setting in both
directions.

`GovueThemeSwitch` is the ready made control for it: a radio group with system, light and dark,
operable with the arrow keys, Home and End, with the active choice announced. The default is the
system setting. Its strings are props, `label`, `systemLabel`, `lightLabel` and `darkLabel`. Left
out, they come from the language layer (see Language), English without it. A prop overrides the
catalogue:

```vue
<GovueThemeSwitch label="Design" system-label="Auto" light-label="Hell" dark-label="Dunkel" />
```

For a narrow header, `compact` shows one icon per mode (system, light, dark) in 44px targets,
about 142px in all. It is the same radio group with the same keys. Each option is named by its
mode ("Light mode"). The group name stays static, the checked option announces the current mode.
The three name props override those names:

```vue
<GovueThemeSwitch compact />
```

For a phone, `cycle` is one 44px button with the icon of the current mode. A click, Enter or
Space moves to the next mode: system, light, dark, then system again. With a site default of dark
and nothing stored, the button shows the moon and the first press goes to system, so on a dark
operating system nothing visibly changes on that press. Its accessible name says the
current mode and the next one ("Theme: Light mode. Next: Dark mode"), from the catalogue key
`govue.theme.cycle`, with `label` and the three name props as overrides. `cycle` wins over
`compact`:

```vue
<GovueThemeSwitch cycle />
```

The switch uses the shared `useTheme` state, and the first `useTheme` call decides its defaults
and storage key. An app with its own default theme or `storageKey` calls `useTheme({ ... })` in
its setup before any switch renders.

`GovueHeader` shows it without markup from the site: set `theme-switch`. The `theme` slot of the
header replaces the switch with the site's own control, and a header without either is unchanged.

```vue
<GovueHeader theme-switch>
  <template #brand>My app</template>
</GovueHeader>
```

A narrow header keeps one row with the cycle button and only the link to the other language
(`others-only`, see Language). Show them below 1024px and the wide parts from there. `hidden` is
`display: none`, so the hidden part is out of the accessibility tree too, and a screen reader
meets one control of each. No header prop and no script is needed:

```vue
<GovueHeader>
  <template #brand>My app</template>
  <template #theme>
    <span class="contents lg:hidden"><GovueThemeSwitch cycle /></span>
    <span class="hidden lg:contents"><GovueThemeSwitch compact /></span>
  </template>
  <template #actions>
    <span class="contents lg:hidden">
      <GovueLanguageSwitch :link-for="linkFor" others-only />
    </span>
    <span class="hidden lg:contents"><GovueLanguageSwitch :link-for="linkFor" /></span>
  </template>
</GovueHeader>
```

Without help, a page paints in the system theme first and switches once the bundle runs. The Go
package `themeboot` removes that flash: it ships a small inline script that reads the same
storage key as `useTheme` and sets `data-theme` and `data-mode` on the root element before the
first paint. Under the default Content-Security-Policy an inline script runs only with the
response's nonce, so `themeboot` takes it from `middleware.Nonce`. `themeboot.Shell` serves the
built `index.html` with the script injected right after the opening head tag, and must sit inside
`middleware.Security`, which makes the nonce:

```go
mux.Handle("GET /{path...}", themeboot.Shell(indexHTML))
```

A server that renders its own page puts `themeboot.Tag(middleware.Nonce(r.Context()))` first in
the head instead. Without a nonce `Tag`, `Inject` and `Shell` panic: a script without one is
blocked silently under the policy, so a missing security middleware must not go unnoticed.
`Shell` then panics per request, which the recover middleware answers with a 500. An app that
gives `useTheme` its own `storageKey` passes the same key with
`themeboot.WithStorageKey("my-key")`, which accepts letters, digits and `. _ : -` and panics on
anything else. The response is sent `Cache-Control: no-store`, because a response with a nonce
must never be cached. A page with no stored choice keeps a `data-theme` the server rendered on the
root element, otherwise `sample`, and leaves `data-mode` off so the system decides. The key and
the attribute names are exported on both sides, `themeboot.StorageKey` and `THEME_STORAGE_KEY`,
and a test runs the shipped script against the composable.

A site that is dark or light by default and prerenders `data-mode="dark"` or `"light"` sets the
same mode on both sides: `useTheme({ mode: 'dark' })` and
`themeboot.WithDefaultMode(themeboot.ModeDark)`. The modes are `ModeLight`, `ModeDark` and
`ModeSystem`, named like `ColorMode`, and anything else panics at startup. The default is
`ModeSystem`, which is the script and the hash of before. On a first visit, with nothing stored,
the script then sets that mode, keeps a matching prerendered `data-mode` and does not read the
system preference. A stored mode wins, a stored system choice included. If the two sides
differ, the page flashes when the bundle starts. The script text changes with the mode, so
`themeboot.Hash` takes the same options.

A landing page that needs real markup for crawlers and a fast first paint can be pre-rendered once
at build time, with no Node process at runtime. The Go server serves the result like any other
static file. Write a small SSR entry that renders the page through `@ostendorf-cloud/govue/server`:

```ts
// src/entry-prerender.ts
import { createGovueI18n } from '@ostendorf-cloud/govue'
import { render as renderPage } from '@ostendorf-cloud/govue/server'

import Landing from './Landing.vue'

export const render = () =>
  renderPage(Landing, {
    setup: (app) => {
      app.use(createGovueI18n({ locale: 'en' }))
    },
  })
```

Put `<!--app-html-->` inside the mount element of `index.html`, then build the entry and run the
script. It writes the markup into the template and fails when the placeholder is missing:

```sh
pnpm exec vite build
pnpm exec vite build --ssr src/entry-prerender.ts --outDir dist-ssr
pnpm exec govue-prerender \
  --entry dist-ssr/entry-prerender.js --template dist/index.html --out dist/index.html
```

The script is plain JavaScript and needs Node 24 or later. With `--out` equal to `--template`, the
marker is consumed, so a second run fails with no placeholder: run it after a fresh `vite build`.

The client starts over the markup with `createApp`, which replaces it, and never with
`createSSRApp`. The markup is rendered with no visitor, so it knows neither the stored theme nor
the browser language. Hydrating it would keep a wrong `aria-checked` or language for a visitor with
a stored dark mode or a German browser, because Vue does not patch attribute mismatches in
production. The prerendered markup serves the first paint and crawlers.

A site with language routes prerenders one page per public route and language instead. The SSR
entry exports `files`, built by `localizedFiles` from the route table:

```ts
// src/entry-prerender.ts
import { createGovueI18n } from '@ostendorf-cloud/govue'
import { localizedFiles, render } from '@ostendorf-cloud/govue/server'

import Page from './Page.vue'
// [{ path: '/', public: true }, { path: '/impressum', public: true }]
import { routes } from './routes'

export const files = (template: string) =>
  localizedFiles(routes, {
    origin: 'https://example.com',
    template,
    render: (variant) =>
      render(Page, {
        props: { source: variant.source },
        setup: (app) => {
          app.use(createGovueI18n({ locale: variant.locale }))
        },
      }),
  })
```

`index.html` holds one `<html>` start tag, `<!--app-head-->` in the head and `<!--app-html-->` in
the mount element. Run the script with `--out-dir`:

```sh
pnpm exec vite build
pnpm exec vite build --ssr src/entry-prerender.ts --outDir dist-ssr
pnpm exec govue-prerender \
  --entry dist-ssr/entry-prerender.js --template dist/index.html --out-dir dist
```

It writes `dist/de/index.html`, `dist/en/index.html`, `dist/de/impressum/index.html`,
`dist/en/impressum/index.html` and `dist/sitemap.xml`. Each page carries its `lang`, a canonical
link and the `hreflang` alternates. Every page has an `x-default`, which points at the German
variant. App routes are left out.
The script refuses a path from the bundle that leaves the directory, a duplicate and a symbolic
link, before it writes anything. It overwrites the files of an earlier run and keeps every other
file. On a language page the client passes the language of the URL:

```ts
createApp(Page)
  .use(createGovueI18n({ locale: localeFromPath(location.pathname) }))
  .mount('#app')
```

The Go server must serve `/de/impressum` itself and not through a directory file server, which
redirects it to `/de/impressum/`. govue ships no directory handler. A site registers its routes
once, in the route table, and the build writes them into `sitemap.xml`. The server reads that
file at startup, so Go holds no second copy:

```go
redirect, err := language.Redirect(language.Config{}) // de and en, German by default
if err != nil { /* ... */ }
mux.Handle("GET /{$}", redirect) // the root only, a prefixed path never reaches it

// For every <loc> of sitemap.xml, with the decoded path p of the loc:
mux.Handle("GET "+p, page)       // GET /de/impressum
mux.Handle("GET /de/{$}", page)  // the language root, written as /de/ in the sitemap
```

`example/site.go` does this with `themeboot.Shell` per page and refuses a `loc` that is not a plain
path under a configured language, a sitemap of more than one origin and a page that links out of
the directory. It opens the directory with `os.OpenRoot`. It also serves `dist/assets/`, the
hashed bundle and stylesheet of a Vite build, with `GET /assets/{file...}`: files only, no
listing, immutable cache headers. Files of `public/` next to `index.html`, such as the favicon,
are not served, a site serves them itself. A route path may not contain `{` or `}`, because the
server registers it as a `ServeMux` pattern. Run the example with `SITE_DIR=dist`. Use the cookie
storage kind of `createGovueI18n` so the redirect sees the visitor's stored choice. A request for
`/de/impressum/` or an unknown prefix answers 404, and `/` answers 302 to the language of the
cookie, then of `Accept-Language`, then German.

Neither mode adds routing, per-request data or hydration. A dialog or other teleported content is
not part of the markup. `useTheme` and `useToasts` keep module level state, so a prerendered page
raises no toast and all pages of one build share one theme. See `docs/concepts/govue.md` for the
boundary.

### Frontend server

A site that runs its frontend and its API as two images builds the frontend image from the
package `frontend`. It serves the Vite build with the prerendered pages, the assets, the
favicon, the sitemap, `robots.txt`, the redirect at `/` and the legal aliases, with the security
headers, and refuses to start without a 404 page or a legal page per language:

```go
s, err := frontend.New(frontend.Config{Build: dist, ThemeColor: "#0f766e", Logger: logger})
if err != nil { /* ... */ }
err = s.Run(ctx, ":8080", ":8081") // the probes and the metrics on the second address
```

`example frontend` runs the example this way. The Ingress, the API on another origin and the
rules are in the section "Frontend server" of `docs/concepts/govue.md`.

A single page app, one `index.html` and `assets/` from `vite build`, sets `App`. Every path the
app's router owns answers `index.html`, `/api/` answers the JSON 404, and no sitemap, 404 page
or legal page is required:

```go
s, err := frontend.New(frontend.Config{
    Build:  dist,
    App:    &frontend.AppConfig{ReservedPrefixes: []string{"/auth/"}},
    Logger: logger,
})
```

An app serves the legal aliases of a prerendered site with `Legal`. `/imprint` and `/privacy`
redirect to the page in the visitor's language, and `/impressum`, `/datenschutz` and
`/datenschutzerklaerung` to the German page. `/terms` and `/agb` do the same for the terms page, and
both need `Terms`. The app's router serves the pages, so
`legalRoutes(pages)` stays in its route table. The language is chosen like on a prerendered site:
the cookie, then `Accept-Language`, then the default.

```go
App: &frontend.AppConfig{Legal: &language.LegalConfig{Terms: true}},
```

An app with no legal pages of its own, such as a service behind a landing site, sets `Origin`. Every
`Location` is absolute then, and the locale forms `/de/imprint`, `/en/privacy` and the rest
redirect to the landing site too. The redirects run through the server's own chain, so they carry
the security headers and take the rate limit. The footer links the same origin with `legalOrigin`.

```go
App: &frontend.AppConfig{Legal: &language.LegalConfig{Origin: "https://example.com"}},
```

```vue
<GovueFooter :legal="['imprint', 'privacy']" legal-origin="https://example.com" />
```

`Origin` is `http` or `https` with a host and nothing else, no credentials, path, query or fragment,
and an error never quotes it. `LegalConfig.Paths()` lists every path the redirects own.

### Legal pages

govue gives the structure of the imprint, privacy and terms pages, never their text. A site adds
`legalRouteDefs(pages)` to its route table, renders each page in `GovueLegalPage` with its own
text, passes `legal` to `GovueFooter` and mounts the redirects in Go:

```go
err := language.HandleLegal(mux, language.LegalConfig{}, nil) // Terms: true for a site that sells
```

Register the catch-all without a method, `mux.Handle("/", ...)`. A `GET /` catch-all panics.

An agreement document, such as a data processing agreement, has its own page type. Pass `agreement`
in the pages next to `imprint` and `privacy`, and render it with `GovueAgreementPage`. It takes the
site's own text as data and shows the parties, the numbered sections and the open notes under one
h1. The page is at `/<code>/agreement`, in the sitemap, with no redirect and no Go setting:

```vue
<GovueAgreementPage
  :parties="[{ role: 'Controller', name: 'Example Inc.', lines: ['1 Sample Street'] }]"
  :sections="[{ heading: 'Subject matter', clauses: ['The text of the first clause.'] }]"
  :notes="[{ ref: 'Section 1', text: 'Still to settle.' }]"
/>
```

After the prerender, `govue-check-legal --dir dist` fails the build when the imprint or privacy page
is missing in a language, or when a prerendered page lacks a link to the imprint, the privacy page
or, where the site has one, the terms page of its own language. The route table and the rules are in
the section "Legal pages" of `docs/concepts/govue.md`.

### Favicon

Every site has a favicon, and a site without one fails instead of shipping the browser's default
icon. The package `favicon` is the contract.

What a site provides:

- One source `favicon.svg` in `web/public/`, its own artwork. A site without a brand mark uses a
  placeholder: a monogram on the site's accent colour.
- The generated PNG files next to it, made with `task favicon:generate` and committed. The target
  needs `imagemagick`, pinned in `mise.toml`. A site copies the target and the pin, and sets
  `FAVICON_DIR` to `web/public`. Nobody edits a PNG by hand.
- A theme colour, a hex value such as `#0f766e`, usually the accent colour.

What govue does:

- `favicon.LoadDir("web/public", "#0f766e")`, or `favicon.Load` on an `fs.FS`, checks that
  `favicon.svg`, `favicon-32x32.png` and `apple-touch-icon.png` exist, are not empty and hold
  what their type says: an `svg` element, the PNG signature. It fails at startup and names every
  bad file with the path it expected, so a site cannot start without them. A symbolic link is
  accepted, the file system decides what it resolves to.
- `themeboot.WithFavicon(icons)` makes `Shell` and `Inject` write the icon links and the
  `theme-color` meta tag right ahead of the boot script, on every page and so in every language.
  `icons.WithDarkThemeColor("#0b1f1c")` writes one `theme-color` tag per mode, and the boot
  script pins both to the colour of a stored mode.
  The links are root absolute, so the frontend build must copy `web/public` to the root of the
  served files. `Shell` panics when it is built, at startup, for a page without a head element
  or one that already carries icon links or a `theme-color` tag, because either would serve no
  icons or serve them twice. `Inject` stays total and returns such a page unchanged, so
  `CheckPages` is the guarantee. A server that renders its own page calls `icons.Links()`.
- A page with its own bar colour: `icons.WithRouteThemeColors` takes a `favicon.ThemeColors`
  pair, light and dark, per page path, and `themeboot.WithPath("/de/imprint")` makes `Shell`,
  `Inject` and `InjectStatic` write that page. `icons.LinksFor(path)` is the markup of one
  page, and `Links()` for a path without an entry. `frontend.Config.ThemeColorRoutes` does it
  per sitemap page. Both colours are required. The favicon files and the touch icon stay the
  site's for every page, and a page that carries its own `theme-color` tag is still refused. The
  tags apply to a full page load, a client side navigation keeps the tags of the loaded page.
- `favicon.CheckPages` is the check a site's own test suite calls on its prerendered pages, and
  `favicon.CheckPage` checks one page. Each reads only the head, the way a browser does:
  comments, script and textarea content do not count, and an unterminated comment runs to the
  end of the page. A link with a `media` query other than `all` does not count, because it is not
  the icon of every screen. Attribute values are entity decoded. Each fails when a page lacks an
  icon link, a link is not a root absolute path, a link points at another file than
  `favicon.svg`, `favicon-32x32.png` or `apple-touch-icon.png` for its role, or the linked file
  is missing, empty or not what its type says. Match the cause with `errors.Is` against
  `favicon.ErrNoLink`, `ErrBadHref`, `ErrWrongFile`, `ErrMissing`, `ErrEmpty` and `ErrInvalid`.

```go
public := os.DirFS("web/public")
if err := favicon.CheckPages(os.DirFS("dist"), public); err != nil {
    t.Fatal(err)
}
```

The example application carries a favicon in `example/web/public/` and passes the check.

`GovueField`, `GovueInput`, `GovueSelect`, `GovueCheckbox`, `GovueSwitch`, `GovueTextarea`,
`GovueFileInput` and `GovueButton` are the form input components, all styled on the same tokens.
`useForm` ties a set of values to validation and a submit function, and hands back the state a
form needs to render itself:

```ts
const form = useForm({
  initial: { title: '' },
  validate: (values) => (values.title.trim() === '' ? { title: 'Please enter a title.' } : {}),
  submit: (values) => client.post('/things', values),
})
```

```vue
<GovueField label="Title" :error="form.errorOf('title')">
  <GovueInput v-model="form.values.title" @blur="form.blur('title')" />
</GovueField>
<GovueButton
  variant="primary"
  type="submit"
  :loading="form.submitting.value"
  @click="form.handleSubmit"
>
  Save
</GovueButton>
```

A failed submit that rejects with the shape `useForm` describes as `ApiError` lands its field
errors on the matching inputs; anything without a matching field shows once as `form.problem`.

An app also gets a typed client for the Go `api` package's JSON error shape. It sends the session
cookie, attaches the CSRF token to every unsafe method and turns a refusal, a timeout or a lost
connection into one `ApiError`:

```ts
import { createClient } from '@ostendorf-cloud/govue'

const client = createClient({ csrfToken: () => csrf.value })
const things = await client.get<Thing[]>('/things')
```

### Uploading a file

`client.upload(path, body, options)` sends a `FormData` as multipart, or a `File` or `Blob` as
the body, with the same CSRF header, credentials, bearer token, 401 hook and `ApiError` mapping
as the JSON calls. It sets no `Content-Type` for a `FormData`, so the browser writes the
boundary, and it allows 120 seconds unless `options.timeoutMs` says otherwise. `options.method`
is `POST` (default), `PUT` or `PATCH`. `fetch` reports no progress for a request body, so there
is no progress callback.

`GovueFileInput` is the file control. It takes `accept` (the list of a native file input) and
`maxSize` in bytes, names both as a hint, and turns a file of another type or above the size
down before anything is sent. The refusal shows under the control, and the `reject` event
carries the file and the reason, `type` or `size`. A file that passes lands in `v-model` as a
`File`, a refused or removed one as `null`. The server still checks every upload.

A reset clears the refusal and the choice. `form.reset()` of `useForm` does it for every
`GovueFileInput` below the component that called `useForm`, with nothing to wire, and the native
`reset` event of a surrounding `<form>` does it too, so `HTMLFormElement.reset()` and a reset
button work. With two `useForm` calls in one component, the one called last reaches the inputs.

```vue
<script setup lang="ts">
const form = useForm({
  initial: { picture: null as File | null },
  validate: (values) => (values.picture ? {} : { picture: 'Please choose a picture.' }),
  submit: (values) => {
    const body = new FormData()
    body.append('picture', values.picture as File)
    return client.upload('/wishes/7/picture', body)
  },
})
</script>

<template>
  <GovueField label="Picture" :error="form.errorOf('picture')">
    <GovueFileInput v-model="form.values.picture" accept="image/png,image/jpeg" :max-size="5242880" />
  </GovueField>
  <GovueButton variant="primary" :loading="form.submitting.value" @click="form.handleSubmit">
    Send
  </GovueButton>
</template>
```

A 413 or 415 from the server arrives as an `ApiError` with the code `request_too_large` or
`unsupported_media_type`. Field details of the answer land on the field like with a JSON call.
`ApiClient` has a new method, so an app that fakes the whole interface in a test adds `upload`.

### The account view

`GovueAccountView` is the page of a signed in account. It takes a `client` from `createClient`
with a `csrfToken`, asks `GET /account/info` once, shows a skeleton while it waits and
`GovueErrorState` with a retry when the request fails. The answer decides which sections show.

| Component           | Does                                                              |
| ------------------- | ----------------------------------------------------------------- |
| `GovuePasswordForm` | Changes the password, emits `changed`, starts no session          |
| `GovueEmailForm`    | Asks for a confirmation link to a new address, emits `requested`  |
| `GovueOidcLink`     | Links the sign-in provider, a bearer client gets no control       |
| `GovueDeleteForm`   | Asks for the password and a confirmation, emits `queued`          |
| `GovueEmailConfirm` | The page behind the link of the confirmation mail                 |
| `GovueDeleteRevoke` | The page behind the link of the deletion notice                   |

- Every component works alone with a `client` and a `path` override. `enabled` false hides it.
- An account without a password gets one short text instead of the password, email and
  deletion forms. The provider section stays. The text names a provider only when `oidc.enabled`
  is on.
- `GovueEmailConfirm` and `GovueDeleteRevoke` need no session. They read the token from the
  address, remove it with `history.replaceState`, keep it in memory only and post after a
  click. A failed request retries with the same button. After a 5xx the mail confirm drops the
  token and asks for a new link, since the server took it.
- `GovueDeleteForm` names the consequence and the period in a confirmation dialog.
  `graceDays` has to equal the server's `Config.DeleteGrace`.
- `GovueOidcLink` shows the outcome of `?link=done` and `?link=failed`. It follows an absolute
  `https:` redirect only.
- Every error shows a catalogue text under `govue.account`, never the server message. A 429
  names the wait from `Retry-After`.
- The `security` slot of the view is left for passkeys and the authenticator app.

```vue
<GovueAccountView :client="client" @password-changed="goToLogin" @deletion-queued="goToLogin" />
```

#### The OIDC link on the server

`page.Config.OIDC` turns the link on. The site passes the `*oidc.Provider` of its sign in, the
login store it already uses (a `*session.Codec`), its `OIDCLinks` and an optional `Landing`, a
path on the site that defaults to `/account`.

```go
handlers, err := page.New(page.Config{
    // ...
    OIDC: &page.OIDCConfig{Provider: provider, Logins: codec, Links: links, Landing: "/account"},
})

mux.Handle("POST /api/v1/account/oidc/link", route(handlers.OIDCLink()))
```

- `OIDCLink` answers `{"redirect": "<provider address>"}` for a signed in cookie session. It
  stores a login with `Link` set in the login cookie. The cookie holds no account id.
- A bearer client gets 403 and no link control. Without a session the route answers 401.
- `OIDCLinks.Link(ctx, id, issuer, subject)` takes the issuer from `Provider.Issuer()` and the
  subject from the verified token. It reports false when another account holds the identity and
  true when the account holds it already. A mail address never links.
- The site keeps one callback route and two `oidc.Handlers` values behind it: its own sign in
  handlers, and `handlers.OIDCLinkHandlers()` for the link. Mount only `Callback` of the second.
  The callback wrapper reads the login cookie and picks one by `Login.Link`:

```go
func (a *app) callback(w http.ResponseWriter, r *http.Request) {
    var login oidc.Login
    // The request still carries the cookie, so the chosen handlers read it again and clear it.
    // discardWriter is a ResponseWriter that drops everything, so this read clears nothing.
    if err := codec.ReadLoginCookie(discardWriter{}, r, &login); err == nil && login.Link {
        handlers.OIDCLinkHandlers().Callback().ServeHTTP(w, r)

        return
    }

    a.signIn.Callback().ServeHTTP(w, r)
}
```

- The link handlers take the account from the session of the callback request, through
  `CurrentIdentity`. No session means no link. They start no session.
- The finish reads the session on the provider's redirect back, which is a cross site
  navigation. With `session.Config.SameSiteStrict` and a provider on another site the browser
  withholds the session cookie, and every link ends in `?link=failed`. The link needs a Lax
  session cookie, the default, or a provider on the same site.
- A taken identity, no session and every provider failure end the same way: a redirect to the
  landing path with `?link=failed`, with no cause. Success redirects with `?link=done`.
- A login whose cookie lacks `Link`, such as a cookie from before this field, still signs in.
- `example/` shows the wiring with an in memory `OIDCLinks`.

#### Several OIDC providers

A site with more than one identity provider passes an `*oidc.Set` instead of one provider.
`Provider` and `Providers` are exclusive, and a site with a single provider changes nothing.

```go
set, err := oidc.LoadSet(os.Getenv) // or oidc.NewSet(configs...)

handlers, err := page.New(page.Config{
    // ...
    OIDC: &page.OIDCConfig{Providers: set, Logins: codec, Links: links, Landing: "/account"},
})

for _, name := range set.Names() {
    mux.Handle("GET "+oidc.LoginPath(name), route(start(name)))       // /login/<name>
    mux.Handle("GET "+oidc.CallbackPath(name), route(callback(name))) // /login/<name>/callback
}
```

The environment cannot be listed, so `OIDC_PROVIDERS` names the providers and each name reads
its own variables. A dash in the name is an underscore in the variable.

| Variable | Meaning |
| --- | --- |
| `OIDC_PROVIDERS` | Names, comma separated, such as `keycloak,example-cloud`. |
| `OIDC_REDIRECT_BASE_URL` | Origin of the site. The redirect URL of a provider is this plus `/login/<name>/callback`. |
| `OIDC_<NAME>_ISSUER` | Issuer URL. Required. |
| `OIDC_<NAME>_CLIENT_ID` | Client id. Required. |
| `OIDC_<NAME>_CLIENT_SECRET` | Client secret. |
| `OIDC_<NAME>_CLIENT_SECRET_FILE` | File that holds the client secret. One of the two is required, both together are an error. |
| `OIDC_<NAME>_REDIRECT_URL` | Redirect URL of this provider. Replaces the base URL form. |
| `OIDC_<NAME>_NAME` | Text of the button. Defaults to the name. |

- A name is `[a-z][a-z0-9]*` with single dashes, at most 32 bytes. `callback` is reserved.
  A duplicate or bad name is a startup error.
- A provider with a missing or conflicting variable is refused at startup. The error lists
  every problem, names the variable and never quotes a value.
- The single provider variables (`OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET` or
  `OIDC_CLIENT_SECRET_FILE`, `OIDC_REDIRECT_URL`) still work. They describe one provider named
  `default`. Mixing both schemes is an error.
- Each login carries its provider name in the signed login cookie. A callback refuses the login
  of another provider before it checks the state or asks for a token. A handler without a name
  refuses a login that has one.
- The link start takes `{"provider": "<name>"}`. The name may be left out only when the set has
  one provider. An unknown name is a 400. Without a name on a single provider site the body
  stays `{}`.
- The info answer adds `oidc.providers`, a list of `{name, label}` in the order of
  `OIDC_PROVIDERS`, only for a set. `GovueOidcLink` shows one button per entry.
- The link keeps the pair issuer and subject. The same subject at two providers is two
  identities, and an identity held by another account is refused for each provider.
- `linked` stays one boolean. Which provider is linked, and unlinking, are not part of this.
- `handlers.OIDCLinkSetHandlers()` replaces `OIDCLinkHandlers()` for a set, which is nil there.
  The site's callback of a provider sends a login with `Link` set to
  `OIDCLinkSetHandlers().Callback(name)`.
- A login cookie in flight during the upgrade has no provider name and is refused by a named
  callback. The visitor starts the login again.
- With more than one provider a subject is unique per issuer only. Key the session and the
  account on `Identity.Issuer` plus `Identity.Subject`, as a derived id that no two pairs can
  share, such as a hash over both parts each behind its length. Never use `Subject` alone and
  never a plain concatenation. `example/` does this in its sign in callback.
- `OIDC_REDIRECT_BASE_URL` is a scheme, a host and an optional path. A query, a fragment and
  userinfo are refused. It is read only with `OIDC_PROVIDERS`: next to the single provider
  variables, or with no provider at all, a value is a startup error that names the variable.
- `example/` reads either scheme. Its tests of several providers set `OIDC_PROVIDERS`, and
  its other tests use the single provider variables. Its routes are `/login/<name>`. The
  provider named `default` keeps `/login` and `/login/callback` too.

#### Account deletion on the server

`page.Config.DeleteData` turns the deletion on. It needs the sender, `From`, `RevokeURL` (the
page of the web app that posts the token) and `Texts.Deletion`. The grace period is seven days
and `Config.DeleteGrace` changes it, at least one hour.

```go
mux.Handle("POST /api/v1/account/delete", checked(handlers.Delete()))
// Outside the session and CSRF chain, behind CORS and the general rate limit.
mux.Handle("POST /api/v1/account/delete/revoke", confirm(handlers.DeleteRevoke()))
```

- `Delete` checks the password, queues the deletion, ends every session and answers 200 with
  `due` and `sessions_ended`. A repeat has no session left and answers 401, sends no mail and
  spends no wrong password budget.
- The revoke token is 32 random bytes and only its hash is stored. `DeleteRevoke` needs no
  session and starts none. An unknown, used or late token answers `token_invalid`. A claimed
  account is late too, whatever the clock says, so a revoke never races the job.
- A queued account must count as unknown on every sign in path, the lookup of a session
  included. `account/page/pagetest` is the suite that checks this against the site's own
  paths.
- `page.RunDeletions` removes the accounts whose grace period is over. govue ships no binary and
  starts no ticker: the site writes a small program and runs it as a CronJob.

```go
func main() {
    ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
    defer stop()

    store, deleteData := openStore(ctx) // the site's own store and data removal

    removed, err := page.RunDeletions(ctx, page.JobConfig{
        Store:      store,
        DeleteData: deleteData,
        Logger:     slog.New(slog.NewJSONHandler(os.Stdout, nil)),
    })
    slog.Info("deletion run done", "removed", removed)

    if err != nil {
        os.Exit(1)
    }
}
```

The chart of the site holds the CronJob. Overlapping runs are safe, because a claim hides an
account for `JobConfig.Lease` (15 minutes by default) and `DeleteAccount` acts once:

```yaml
apiVersion: batch/v1
kind: CronJob
metadata:
  name: {{ include "app.fullname" . }}-delete-accounts
spec:
  schedule: "17 * * * *"
  concurrencyPolicy: Forbid
  jobTemplate:
    spec:
      backoffLimit: 0
      template:
        spec:
          restartPolicy: Never
          containers:
            - name: delete-accounts
              image: "{{ .Values.image.repository }}:{{ .Values.image.tag }}"
              command: ["/delete-accounts"]
```

### MCP endpoint guard

`mcpauth` guards an MCP server endpoint. It holds no protocol, no tool and no scope list: the
product keeps those, and implements `mcpauth.Store`, three methods over its own token table.

```go
guard, err := mcpauth.New(mcpauth.Config{
    Store:          store,                                  // the product's table
    Logger:         logger,
    Prefix:         "acme_",                                // every secret starts with it
    FailedAttempts: ratelimit.New(10, time.Minute, 10_000), // per client address
    Calls:          ratelimit.New(60, time.Minute, 10_000), // per token, optional
    MaxBodyBytes:   64 << 10,                               // body cap, no default
    Origins:        []string{"https://app.example.com"},    // browser origins, none by default
})
mux.Handle("POST /mcp", guard.Middleware(mcpHandler))

secret, token, err := guard.Mint(ctx, mcpauth.Token{Owner: userID, Name: "laptop", Scope: "read"}, 30*24*time.Hour)
```

- `Mint` returns the secret once. Only its SHA-256 is stored.
- A request with no Origin header passes. One with an Origin not on the list answers 403 before
  any token is read. The list is the same rule as `LegalConfig.Origin`, and `null` is refused.
- A missing, malformed, unknown, revoked or expired token gets one identical 401. Each failure
  spends from the budget of the client address after the store lookup, and an empty budget
  answers 429 with `Retry-After`. The budget limits the noise, not the guesses: an address with an
  empty budget still costs one lookup per request, and a correct secret from it still passes. The
  256 bit secret is what protects a token. A valid token spends nothing from the budget.
- A product behind a reverse proxy sets `Config.ClientIP`. With `nil` the guard trusts no proxy,
  so every client shares one failure budget.
- The handler reads the token with `mcpauth.FromContext`, checks `guard.Allows(token, need)` and
  answers a shortfall itself. `Config.Covers` sets whether one scope includes another.
- `mcpauth.Audit(recorder, token)` returns the hook a change calls inside its transaction. A
  failed hook rolls the change back. The entry names the token and holds no secret.
- `Config.OnRefusal` is called once for a token that was looked up and refused, with the
  reason (`unknown`, `revoked` or `expired`), the token id when the store found one, and a copy of the
  request without its `Authorization` header and body. It never gets the secret or its hash. It
  runs synchronously before the refusal is written, so it must be fast and must do the same work
  for every reason, for example hand the entry to a bounded queue. An error or a panic of the
  hook changes nothing in the answer.
- The guard reads the body once, under `Config.MaxBodyBytes`, and the handler gets the same bytes.
  A longer body answers 413, a JSON-RPC array answers 400. The guard looks at the first byte and
  never parses the JSON.

A product with no accounts uses `mcpauth.NewAnonymous` instead. It takes no token:

```go
guard, err := mcpauth.NewAnonymous(mcpauth.AnonymousConfig{
    PerClient:    ratelimit.New(30, time.Minute, 10_000), // per client, no default
    Global:       ratelimit.New(300, time.Minute, 1),     // over every client, no default
    MaxBodyBytes: 64 << 10,                               // body cap, no default
    CallTimeout:  30 * time.Second,                       // deadline per call, no default
    TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}, // or Direct: true
    Origins:      []string{"https://app.example.com"},    // browser origins, none by default
})
mux.Handle("POST /mcp", guard.Middleware(mcpHandler))
```

- Only `POST` passes, any other method answers 405. The Origin rule is the one of the token mode.
- A request spends one unit from the budget of its client, then one from the global budget, and an
  empty budget answers 429 with `Retry-After`. The per process budgets multiply across replicas.
- Either `TrustedProxies` or `Direct` is required, never both. The listed prefixes must not add up
  to a whole address family: a `/0` is refused, and so is `0.0.0.0/1` with `128.0.0.0/1` or `::/1`
  with `8000::/1`. A client could otherwise pick its own budget key. `PerClient` and `Global` must
  be two limiters.
- The handler runs with a context that ends after `CallTimeout`. It is cooperative: a handler that
  ignores its context runs on, and the write timeout of the server stays the hard bound.
- A stream or a subscription needs the MCP protocol and stays in the product.

The package doc and `docs/concepts/govue.md#mcp-endpoint-guard` have the full contract.

## Heading levels

A page has one `h1`, set through `GovuePage`'s `title`. A component that renders a heading takes
its level from the caller where the right level depends on the place it is used, so the outline
of a page has no skipped level.

`GovueCard` renders its `title` at level 2 by default, which fits a card directly under the page's
`h1`. A card inside a section headed by an `h2` passes `:heading-level="3"`. The prop takes 2 to 6
and the styling is the same for every level. An invalid value falls back to level 2. Write
`:heading-level="3"` with the colon: `heading-level="3"` passes the string `"3"`, which is invalid.

```vue
<GovueCard title="Recent activity">...</GovueCard>
<GovueCard title="Sessions" :heading-level="3">...</GovueCard>
```

`GovueEmptyState` and `GovueErrorState` take the same `heading-level` prop, with the same type
(`HeadingLevel`), the same default of 2 and the same fallback to 2. Pass `:heading-level="3"` when
the state sits in a card or section headed by an `h2`.

```vue
<GovueCard title="Sessions">
  <GovueEmptyState :heading-level="3" />
</GovueCard>
```

`GovueDialog` renders its title through a dialog title (an `h2`, in its own portal, outside the
page outline) and keeps its level.

## Language

Every component text is available in German and English, through `vue-i18n` in Composition API
mode. `vue-i18n` is a peer dependency, `^11.1.5`, so the app and govue share one copy. Install
the plugin once:

```ts
import { createApp } from 'vue'
import { createGovueI18n } from '@ostendorf-cloud/govue'

createApp(App).use(createGovueI18n()).mount('#app')
```

The language is chosen in this order: the stored choice, then the browser (`navigator.languages`,
first supported entry, a region code such as `de-AT` counts as `de`), then German. A stored
value that is not a known language is ignored. Without a `window` (a server render or a
prerender) nothing is read and the language is German, because Node defines `navigator` and
`localStorage` itself and they would describe the build host, not a visitor. The `locale` option
forces a language; an unknown code gives German. The plugin sets `lang` on the document element,
and keeps it in step when the language changes by any route.

`GovueLanguageSwitch` is the control. It is a native select, with each language written in its
own language (Deutsch, English), a 44px target and its accessible name in the active language.
Changing it keeps the visitor on the page and keeps focus on the select. It emits `change`.

```vue
<GovueLanguageSwitch />
```

With `linkFor`, each language is a real link to the same page in that language, with `hreflang`
and `lang`, and `navigate` hands a plain click to the router. `othersOnly` leaves the current
language out, so with two languages the switch is one link to the other one:

```vue
<GovueLanguageSwitch
  :link-for="(code) => localizedPath(route.path, code)"
  :navigate="(href) => (router.push(href), true)"
  others-only
/>
```

Without the plugin, components stay English, as before, and `GovueLanguageSwitch` throws a
setup error. A text prop (`confirmLabel`, `retryLabel`, `label`, ...) always wins over the
catalogue.

### Where the choice is kept

`storage` picks the backend. It never throws: blocked storage means no stored choice.

```ts
createGovueI18n({ storage: { kind: 'local', key: 'my-site-lang' } }) // default: govue-language
createGovueI18n({ storage: { kind: 'cookie', name: 'lang' } }) // signed in app areas
createGovueI18n({ storage: { kind: 'custom', get: () => account.language, set: saveToAccount } })
createGovueI18n({ storage: { kind: 'none' } })
```

- The cookie is a functional preference cookie. It holds a language code, identifies nobody and
  is written only when the visitor picks a language.
- Its attributes are `Path=/`, `Max-Age` of one year (`maxAge` overrides it), `SameSite=Lax`,
  `Secure` on https, and no `HttpOnly`, because the client has to read it.
- A cookie `name` with anything but letters, digits, `.`, `_` and `-`, and a `maxAge` that is not
  a non-negative integer, are ignored silently: the defaults apply.
- The `custom` backend reads synchronously, because the first render needs the language. A value
  that loads later is applied with `setLocale(code, { persist: false })` from `useLanguage()`.
- No path prefix is involved. Routing by `/de/` and `/en/` is a separate concern.

### Your own messages

Pass them to the plugin, or merge them later on the instance. Your messages load after govue's,
so a key can be overridden. Keep your own keys out of the `govue.` namespace.

```ts
const govueI18n = createGovueI18n({
  messages: { de: { site: { title: 'Start' } }, en: { site: { title: 'Home' } } },
})
govueI18n.i18n.global.mergeLocaleMessage('en', { site: { more: 'More' } })
```

Use them with `useI18n()` as usual.

Messages use vue-i18n syntax. A bare `|` is a plural separator, `@` starts a linked message, and
`{` and `}` open a placeholder. Write a literal one as a quoted literal: `{'|'}`, `{'@'}`,
`{'{'}` and `{'}'}`, for example `"mail{'@'}host"`. Without it, `A | B` renders only `A`, and
`a@b.de` fails to compile.

### Formal German

The German catalogue says "du". A site that addresses visitors as "Sie" passes `formality`:

```ts
createGovueI18n({ formality: 'formal' }) // default: 'informal'
```

It loads the formal German catalogue, which has the same keys, under the locale `de`. The switch
still lists one German, `lang` stays `de` and the routes stay `/de/`. English has one register
and does not change. Pass the option in the browser entry and in the prerender `render`
callback, so both say the same. Your own `messages` still override single keys.
`formalCatalogues` and `catalogueFor(code, formality)` give a script the texts of a register.

### An app that already uses vue-i18n

Pass the instance, created with `legacy: false`. govue merges its catalogue into it and shares
it, so there is one instance. The app installs its own instance itself. The plugin then leaves
the instance's locale alone, so the app's router stays in charge; pass `detect: true` to run the
choice order anyway, or `locale` to force one.

```ts
const i18n = createI18n({ legacy: false, locale: 'de', fallbackLocale: 'de', messages })
app.use(i18n).use(createGovueI18n({ i18n }))
```

### Adding a language

Add a catalogue file next to `web/src/i18n/de.ts`, and one line in `web/src/i18n/catalogues.ts`.
The switch, the choice order and the completeness test all read that list. The test fails the
build when a language lacks a key or uses other named placeholders than German.

## Generating a theme

A consumer with no design background can still get a full, accessible theme: the `web/` package
ships a generator that turns a handful of seed colours into a complete `base.css`-shaped theme
file, validated against the same WCAG 2.2 AA check `contrast.test.ts` runs on every theme in this
repository.

The generator's code is public and lives here. A consumer's own seed colours and the CSS file the
generator produces for them are not: they are never committed to govue. They belong in the
consumer's own repository, imported next to `base.css` exactly like a hand-authored theme.

A seed configuration is a small JSON file. `neutral` and `accent` are required; the four semantic
colours are optional and default to generic hues already documented in `base.css`:

```json
{
  "name": "acme",
  "seeds": {
    "neutral": "#51637a",
    "accent": "#d4863a"
  }
}
```

Running it means checking out govue at the version the consumer depends on, installing `web/`'s
dependencies, and running the generator against that file:

```sh
git clone https://github.com/ostendorf-cloud/govue
cd govue
git checkout v0.1.0
cd web
pnpm install
pnpm theme:generate -- --config seeds.json --out theme.css
```

The command prints the theme's name and the output path, and any warning about the seed colours
themselves, for instance an accent too close in hue to the neutral ramp to read as an accent. A
seed combination that cannot clear WCAG 2.2 AA is rejected with the failing pairs named, and no
file is written.

`theme.css` then moves into the consumer's own repository and is imported the same way `sample.css`
is above:

```css
@import '@ostendorf-cloud/govue/styles.css';
@import './theme.css';
```

## Configuration

Every package that takes a struct applies a documented default when a field is left zero, except
where noted below. No package reads the environment by itself; `envconf` is for an application
that wants to build such a struct from environment variables, but its own defaults are per call,
not a struct field.

### session.Config

| Field            | Default                                            |
| ---------------- | -------------------------------------------------- |
| `CookieName`     | `__Host-session`                                   |
| `AllowPlainHTTP` | `false`: the cookie carries the `Secure` attribute |
| `SameSiteStrict` | `false`: `SameSite=Lax`                            |
| `Persistent`     | `false`: no `Max-Age`, the cookie is session only  |
| `Idle`           | 2 hours                                            |
| `Lifetime`       | 12 hours                                           |
| `TouchEvery`     | 1 minute                                           |
| `Now`            | `time.Now`                                         |

`Store` has no default; it is required.

### oidc.Config

| Field         | Default                           |
| ------------- | --------------------------------- |
| `Scopes`      | `openid`, `profile`, `email`      |
| `GroupsClaim` | `groups`                          |
| `AuthParams`  | none                              |
| `HTTPClient`  | a client with a 10 second timeout |
| `Now`         | `time.Now`                        |

`Issuer`, `ClientID`, `ClientSecret` and `RedirectURL` have no default; they are required.

### middleware.CORSConfig

| Field         | Default                                         |
| ------------- | ----------------------------------------------- |
| `Methods`     | `GET`, `HEAD`, `POST`, `PUT`, `PATCH`, `DELETE` |
| `Headers`     | `Content-Type`                                  |
| `Credentials` | `false`                                         |
| `MaxAge`      | 0: no `Access-Control-Max-Age` header is sent   |

`Origins` has no default; at least one origin is required.

### middleware.Security

`Security`'s zero value sends almost nothing. Build it with `DefaultSecurity`, whose fields are:

| Field                   | Default                                                                                                                                 |
| ----------------------- | --------------------------------------------------------------------------------------------------------------------------------------- |
| `Policy`                | `DefaultPolicy()`: default-deny CSP, a per-response nonce for inline script and style, `worker-src 'self'` for same origin workers      |
| `HSTS`                  | 1 year                                                                                                                                  |
| `HSTSIncludeSubDomains` | `true`                                                                                                                                  |
| `HSTSPreload`           | `true`                                                                                                                                  |
| `ReferrerPolicy`        | `strict-origin-when-cross-origin`                                                                                                       |
| `PermissionsPolicy`     | denies accelerometer, browsing-topics, camera, display-capture, geolocation, gyroscope, magnetometer, microphone, midi, payment and usb |
| `FrameOptions`          | `DENY`                                                                                                                                  |
| `COOP`                  | `same-origin`                                                                                                                           |
| `CORP`                  | `same-origin`                                                                                                                           |
| `RobotsTag`             | empty: the header is omitted                                                                                                            |

### middleware.RateLimit

| Field      | Default                                                               |
| ---------- | --------------------------------------------------------------------- |
| `ClientIP` | `nil`: every request shares one bucket                                |
| `Respond`  | `nil`: answers with the `api` package's error shape and `Retry-After` |

`Limiter` has no default; it is required.

### ratelimit.New

Not a struct, a constructor: `New(burst, per, maxKeys)`. `per` at or below zero becomes 1 second,
and `maxKeys` below 1 becomes 1. `burst` has no floor: zero refuses every request for every key.

`Limiter.Peek(key)` answers whether `Take` would be allowed, with the same wait, and spends
nothing and tracks no new key. It is for limiting failed attempts, such as wrong API keys per
client address: check the address with `Peek` before the key lookup, and call `Take` only after
a failed lookup.

### httpserver.Config

| Field               | Default                                    |
| ------------------- | ------------------------------------------ |
| `ReadHeaderTimeout` | 5 seconds                                  |
| `ReadTimeout`       | 15 seconds                                 |
| `WriteTimeout`      | 30 seconds                                 |
| `IdleTimeout`       | 60 seconds                                 |
| `MaxHeaderBytes`    | 64 KiB                                     |
| `ShutdownTimeout`   | 20 seconds                                 |
| `DrainDelay`        | 2 seconds                                  |
| `BeforeShutdown`    | `nil`: nothing runs before the drain delay |

`Addr`, `Handler` and `Logger` have no default; `Addr` is required only for `Run`.

`csrf` takes no struct: `New` takes the one required `Expected` function, and `TrustOrigin` and
`OnRefusal` are called during setup, not through fields.

### database.Config

`database.LoadConfig(getenv)` reads these variables. A zero field of a `Config` written in code
takes the same default.

| Field            | Variable                              | Default                                  |
| ---------------- | ------------------------------------- | ---------------------------------------- |
| `Host`           | `DB_HOST`                             | none, required                           |
| `Port`           | `DB_PORT`                             | 5432                                     |
| `Name`           | `DB_NAME`                             | none, required                           |
| `User`           | `DB_USER`                             | none, required                           |
| `Password`       | `DB_PASSWORD` or `DB_PASSWORD_FILE`   | none, required, never printed            |
| `SSLMode`        | `DB_SSLMODE`                          | `verify-full`                            |
| `SSLRootCert`    | `DB_SSLROOTCERT`                      | none, see below                          |
| `MaxConns`       | `DB_MAX_CONNS`                        | 10, from 1 to 100                        |
| `ConnectTimeout` | `DB_CONNECT_TIMEOUT`                  | 5 seconds, from 1 second to 1 minute     |

`Password` is a `database.Secret`, built with `database.NewSecret`. `verify-ca` and
`verify-full` need the root certificate: a PEM file of the CA that signed the server's
certificate, at most 1 MiB, or `system` for the system's roots with `verify-full` only. `allow`
and `prefer` are refused, and `disable` and `require` refuse a root certificate. A unix socket
path, brackets and a list of hosts are refused in `Host`. The section
[Database](docs/concepts/govue.md#database) of the concept doc has the wiring, the migrations and
the reasons.

## Development

```sh
task setup
task check
```

`task setup` installs the pinned toolchain through `mise`. `task check` runs every check one
after another, including `go vet`, `golangci-lint run` and `go test -race`; `task --list` shows
one target per check, and CI runs one job per target.

The tests of `database` against a real PostgreSQL run when `GOVUE_TEST_DATABASE_URL` is set and
skip otherwise. `example/compose.yaml` starts a local server and names the URL to export.

The `web:` targets cover the Vue half: `web:lint`, `web:format`, `web:types`, `web:test` and
`web:build`. Each installs `web/`'s dependencies from the lockfile first, so one of them works on
its own in a fresh checkout. `task web:fmt` writes the formatting the check only reports.

## Releasing

[release-me](https://github.com/ostendorf-cloud/release-me) owns the version, `CHANGELOG.md` and
the tag. Conventional Commits decide the bump, and merging the release pull request it maintains
cuts the release. Never tag by hand and never edit the changelog.

One tag covers both halves: the Go module path resolves it, and a frontend pins it in its git
dependency.

After the tag exists, the release workflow warms the Go module proxy. It runs
`go list -m github.com/ostendorf-cloud/govue@<tag>` and then `@latest` against proxy.golang.org,
and waits until `@latest` names the tag. It tries 30 times, 20 seconds apart. A pre-release tag is
only requested, because `@latest` never names one. When one run releases several tags, only the
highest stable tag waits for `@latest` and the others are only requested. It is
`.github/scripts/warm-go-proxy.sh`, run by the job `warm-go-proxy` of `release.yaml`. That job
needs the release job and starts only when a release was made. It holds no permission and no
token, and it changes neither the tag nor the release.

The reason is an order of events seen at v0.13.0. The proxy still answered `@latest` with v0.12.0
while the tag existed, and the Renovate pull requests of two consumers then changed `web/` but not
`go.mod` and `go.sum`, so the two halves drifted. The proxy answered correctly after one request
had named the new version. Whether Renovate's Go manager reads `@latest` is not verified. The
step closes the window either way.

If the job fails, the release run is red and its annotation quotes what the proxy answered. The
tag and the release stay as they are. Re-run the failed job `warm-go-proxy` on its own: it takes
the tags from the finished release job and does not run release-me again. Or run
`go list -m github.com/ostendorf-cloud/govue@<tag>` by hand with
`GOPROXY=https://proxy.golang.org`. Do either before a consumer is bumped.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for how to propose a change. See
[SECURITY.md](SECURITY.md) for how to report a vulnerability.

## License

Apache-2.0. See `LICENSE`.
