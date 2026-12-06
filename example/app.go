// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/page"
	"github.com/ostendorf-cloud/govue/analytics"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/appassoc"
	"github.com/ostendorf-cloud/govue/clientip"
	"github.com/ostendorf-cloud/govue/contact"
	"github.com/ostendorf-cloud/govue/csrf"
	"github.com/ostendorf-cloud/govue/database"
	"github.com/ostendorf-cloud/govue/favicon"
	"github.com/ostendorf-cloud/govue/health"
	"github.com/ostendorf-cloud/govue/language"
	"github.com/ostendorf-cloud/govue/mcpauth"
	"github.com/ostendorf-cloud/govue/metrics"
	"github.com/ostendorf-cloud/govue/middleware"
	"github.com/ostendorf-cloud/govue/oidc"
	"github.com/ostendorf-cloud/govue/passkey"
	"github.com/ostendorf-cloud/govue/passkey/passkeytest"
	"github.com/ostendorf-cloud/govue/ratelimit"
	"github.com/ostendorf-cloud/govue/session"
	"github.com/ostendorf-cloud/govue/session/devicehttp"
)

// maxRateLimitKeys bounds the number of distinct client addresses the rate
// limiter tracks at once, so a flood of one-shot addresses cannot grow its
// map without bound; see the ratelimit package for how that bound works.
const maxRateLimitKeys = 100_000

// maxSessions bounds the number of sessions the memory store tracks at once,
// so an anonymous session minted per unauthenticated caller cannot grow its
// map without bound; see the session package for how that bound works.
const maxSessions = 10_000

// app holds every dependency this example wires together. It is the source
// of truth this repository points at for the order a middleware chain has
// to run in; see (*app).handler.
type app struct {
	logger *slog.Logger
	cfg    config

	clientIPs *clientip.Resolver

	sessions   *session.Manager
	loginCodec *session.Codec
	protector  *csrf.Protector

	// oidcSet is every identity provider of the sign in and the link, by name.
	oidcSet *oidc.Set

	// accounts are the local account handlers, with their own stricter rate
	// limit. See buildAccounts.
	accounts     *account.Handlers
	accountStore *renamedLogins
	// recovery holds the recovery codes of the two step login, in memory. Nil
	// mounts no recovery route. See buildAccounts.
	recovery      account.RecoveryStore
	authLimiter   *ratelimit.Limiter
	authRateLimit *middleware.RateLimit

	// accountLimiter is the wrong password budget per account, the one value
	// the password change and the account page both hold. See buildAccounts.
	accountLimiter *ratelimit.Limiter
	accountPage    *page.Handlers
	// pageLinks are the linked identities of the account page, in memory.
	pageLinks *memoryLinks
	// registrar turns the identity of a provider into a local account at the
	// callback. See buildAccountPage.
	registrar *page.OIDCRegistrar
	// pageSender and pagePending are the mail change's fake sender and pending
	// store, and pageConfirmCORS the CORS handler of its confirm route, which
	// sits outside the session chain. See buildAccountPage.
	pageSender      *fakeSender
	pagePending     *page.MemoryStore
	pageConfirmCORS *middleware.CORS

	// passkeys are the passkey handlers and passkeyStore their memory store.
	// Both are nil unless PASSKEY_RP_ID is set. See buildPasskeys.
	passkeys     *passkey.Handlers
	passkeyStore *passkeytest.MemoryStore
	// passkeyRateLimit is the limit of the passkey begin and finish routes,
	// a bucket of its own: see buildPasskeys.
	passkeyRateLimit *middleware.RateLimit

	// devices are the token handlers of a native app, over the same accounts.
	// See buildDevices.
	devices *devicehttp.Handlers

	// contact is the stateless contact form and contactSender its fake mail
	// sender. See buildContact.
	contact       *contact.Handler
	contactSender *fakeSender
	// contactCORS is the CORS handler of the contact routes, without
	// credentials.
	contactCORS *middleware.CORS

	// mcp is the guard of the anonymous MCP endpoint. See buildMCP.
	mcp *mcpauth.Anonymous

	health *health.Registry

	// db is the PostgreSQL pool, nil unless DB_HOST is set. Its migrations
	// are migrationFiles.
	db *database.DB

	httpMetrics    *metrics.HTTP
	metricsHandler http.Handler

	limiter   *ratelimit.Limiter
	rateLimit *middleware.RateLimit
	cors      *middleware.CORS
	// appOrigins and appCORS are the native app mode. Both are zero and nil
	// unless APP_ORIGINS is set. appOrigins feeds Issue and appCORS and
	// nothing else.
	appOrigins middleware.AppOrigins
	appCORS    *middleware.AppCORS

	security  middleware.Security
	accessLog middleware.AccessLog

	// analytics counts page views through Umami. It is never nil after
	// newApp, and inert unless UMAMI_URL and UMAMI_WEBSITE_ID are set.
	analytics *analytics.Client

	notes *noteStore

	icons favicon.Icons

	// assoc serves the app association files. It is nil unless the
	// configuration names an app.
	assoc *appassoc.Handlers

	// site and languageRedirect serve the prerendered language pages. Both
	// are nil without SITE_DIR.
	site             *site
	languageRedirect http.Handler
	// legal configures the redirects of the legal pages, nil without
	// SITE_DIR.
	legal *language.LegalConfig
	// siteRoot is the open site directory, nil without SITE_DIR. Pages are
	// read from it at startup and assets on every request, so it stays open
	// until close.
	siteRoot *os.Root
}

// analyticsCloseTimeout is how long close waits for the queued page views to
// reach Umami before it gives up on them.
const analyticsCloseTimeout = 5 * time.Second

// close lets the mails of the account page that were answered and have not left
// yet finish, within closeWait, sends the page views still queued, within
// analyticsCloseTimeout, and releases the database pool and the site directory.
// It runs after the server stopped taking requests. It is safe to call without
// SITE_DIR, without Umami and without a database.
func (a *app) close() error {
	var problems []error
	if a.accountPage != nil {
		ctx, cancel := context.WithTimeout(context.Background(), closeWait)
		defer cancel()
		problems = append(problems, a.accountPage.Wait(ctx))
	}
	if a.analytics != nil {
		ctx, cancel := context.WithTimeout(context.Background(), analyticsCloseTimeout)
		defer cancel()
		problems = append(problems, a.analytics.Close(ctx))
	}
	if a.db != nil {
		a.db.Close()
	}
	if a.siteRoot != nil {
		problems = append(problems, a.siteRoot.Close())
	}
	return errors.Join(problems...)
}

// themeColor is the accent of the example theme, the colour browsers tint
// their toolbar with.
const themeColor = "#904769"

// publicFiles holds the favicon files, generated from favicon.svg with the
// favicon:generate task target. A site embeds its web/public the same way, or
// serves the built frontend's copy of it.
//
//go:embed all:web/public
var publicFiles embed.FS

// migrationFiles holds the example's schema, numbered NNNN_name.sql. A
// product embeds its own the same way and hands the directory to
// database.DB.MigrateUntilReady.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// migrationDir is the directory inside migrationFiles.
const migrationDir = "migrations"

// siteDirFailure names SITE_DIR and the kind of failure of opening it, and
// not the path: the *fs.PathError of os.OpenRoot quotes it, and a refused
// configuration value is never shown. A missing directory and a refused open
// stay matchable with errors.Is.
func siteDirFailure(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("example: SITE_DIR: cannot open the directory: %w (the path is not shown)", fs.ErrNotExist)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("example: SITE_DIR: cannot open the directory: %w (the path is not shown)", fs.ErrPermission)
	default:
		return errors.New("example: SITE_DIR: cannot open the directory: it is not a readable directory (the path is not shown)")
	}
}

// newApp constructs every dependency from cfg. It returns every construction
// problem at once, the same way loadConfig does, rather than stopping at the
// first one.
func newApp(cfg config, logger *slog.Logger) (*app, error) {
	a := &app{
		logger:    logger,
		cfg:       cfg,
		clientIPs: clientip.NewResolver(cfg.trustedProxies),
		notes:     &noteStore{},
	}

	var problems []error
	fail := func(err error) {
		if err != nil {
			problems = append(problems, err)
		}
	}

	sessions, err := session.New(session.Config{
		Store:          session.NewMemoryStore(cfg.now, maxSessions),
		AllowPlainHTTP: cfg.allowPlainHTTP,
		Now:            cfg.now,
		// Device sessions are on, so a bearer request authenticates by its
		// token. The memory store signs every app out on a restart. A
		// product with apps writes a shared store.
		Devices: session.DeviceConfig{Store: session.NewMemoryDeviceStore(cfg.now, maxSessions)},
		// A failed bearer request gets this application's one error shape.
		// The middleware has already set WWW-Authenticate and no-store.
		OnBearerRefusal: func(w http.ResponseWriter, r *http.Request) {
			api.WriteError(w, r, api.Unauthenticated("the token is not valid"))
		},
	})
	fail(err)
	a.sessions = sessions

	loginCodec, err := session.NewCodec(session.CodecConfig{Key: cfg.sessionKey, AllowPlainHTTP: cfg.allowPlainHTTP})
	fail(err)
	a.loginCodec = loginCodec

	// Expected is the one place this application connects the session
	// layer to csrf, which never imports session itself: it reads the
	// session a request carries and derives that session's token.
	protector, err := csrf.New(func(r *http.Request) (string, bool) {
		s, ok, err := a.sessions.Read(r.Context(), r)
		if err != nil || !ok {
			return "", false
		}
		return csrf.Token(cfg.csrfKey, s.ID), true
	})
	fail(err)
	a.protector = protector
	// The default plain text refusal is replaced so a refused request gets
	// this application's one error shape like everything else, never a
	// response body that looks different depending on which middleware
	// refused it.
	a.protector.OnRefusal(func(w http.ResponseWriter, r *http.Request, _ error) {
		api.WriteError(w, r, api.PermissionDenied("cross origin or stale request, please reload"))
	})
	for i, origin := range cfg.allowedOrigins {
		if err := a.protector.TrustOrigin(origin); err != nil {
			fail(fmt.Errorf("example: ALLOWED_ORIGINS entry %d: %w", i+1, err))
		}
	}
	// App mode: a native app's bearer request skips the CSRF check. That is
	// safe only because every route sits behind the session middleware,
	// which never reads the cookie on such a request. See (*app).handler.
	a.protector.ExemptBearer()

	// The configs are copied before the HTTP client is set, so the config the
	// caller holds stays as it was.
	providers := make([]oidc.ProviderConfig, len(cfg.oidcConfigs))
	copy(providers, cfg.oidcConfigs)
	for i := range providers {
		providers[i].Config.HTTPClient = cfg.oidcHTTP
	}
	set, err := oidc.NewSet(providers...)
	fail(err)
	a.oidcSet = set

	// The favicon files are embedded from web/public, the one path a site keeps
	// them at. A missing or empty file fails startup here, naming the file.
	public, err := fs.Sub(publicFiles, "web/public")
	if err != nil {
		fail(fmt.Errorf("example: favicon directory: %w", err))
	} else {
		icons, err := favicon.Load(public, themeColor)
		fail(err)
		a.icons = icons
	}

	// The language site is the output of the prerender step. The sitemap in
	// it lists the pages, so Go needs no copy of the route table.
	if cfg.siteDir != "" {
		redirect, err := language.Redirect(language.Config{Languages: siteLanguages})
		fail(err)
		a.languageRedirect = redirect
		// The legal redirects are checked here, on a mux of their own, so a
		// bad configuration fails startup with the other errors. handler
		// registers them again on the real mux. The example sells nothing,
		// so it has no terms page and leaves Terms off: /terms and /agb then
		// answer 404 instead of redirecting to a missing page.
		a.legal = &language.LegalConfig{Config: language.Config{Languages: siteLanguages}}
		fail(language.HandleLegal(http.NewServeMux(), *a.legal, nil))
		// OpenRoot, not DirFS: the root refuses a symbolic link that leaves
		// the directory, so a page or an asset can never be read from
		// outside it. A page that links out fails startup, naming the page.
		root, err := os.OpenRoot(cfg.siteDir)
		if err != nil {
			fail(siteDirFailure(err))
		}
		if err == nil {
			a.siteRoot = root
			site, err := loadSite(root.FS(), siteLanguages, a.icons)
			fail(err)
			a.site = site
		}
	}

	if !cfg.assoc.IsEmpty() {
		assoc, err := appassoc.New(cfg.assoc)
		fail(err)
		a.assoc = assoc
	}

	a.health = health.New()
	// A real dependency, a database or the identity provider, would be
	// pinged here. The example has none: the in-memory notes store cannot
	// fail, so this check only demonstrates that readiness runs it and
	// reports it by name.
	a.health.Add("notes-store", 0, func(context.Context) error { return nil })

	// The database is optional here, so the example runs without one. A
	// product that has one always opens it. Open does not connect, and the
	// check keeps readiness at 503 until the database answers and
	// MigrateUntilReady, started in run, has applied the schema. Liveness
	// never runs it.
	if cfg.database != nil {
		// newApp has no context of its own. Open uses it only while it
		// builds the pool, it does not connect.
		db, err := database.Open(context.Background(), *cfg.database)
		fail(err)
		if err == nil {
			a.db = db
			a.health.Add("database", 0, db.Check)
		}
	}

	registry := metrics.NewRegistry()
	a.httpMetrics = metrics.NewHTTP(registry)
	a.metricsHandler = metrics.Handler(registry)

	a.limiter = ratelimit.New(cfg.rateLimitBurst, cfg.rateLimitPer, maxRateLimitKeys)
	rateLimit, err := middleware.NewRateLimit(middleware.RateLimitConfig{Limiter: a.limiter, ClientIP: a.clientIPs})
	fail(err)
	a.rateLimit = rateLimit

	fail(a.buildAppOrigins())
	fail(a.buildAccounts())
	fail(a.buildContact())
	fail(a.buildMCP())
	fail(a.buildPageConfirmCORS())

	cors, err := middleware.NewCORS(middleware.CORSConfig{
		Origins: cfg.allowedOrigins,
		// csrf.HeaderName is added so a cross-origin preflight allows the
		// header the protector requires on the real request that follows.
		Headers:     []string{"Content-Type", csrf.HeaderName},
		Credentials: true,
	})
	if err != nil {
		fail(fmt.Errorf("example: ALLOWED_ORIGINS for the web CORS: %w", err))
	}
	a.cors = cors
	fail(a.buildAppCORS())

	a.security = middleware.DefaultSecurity()
	if cfg.allowPlainHTTP {
		// A browser that reached this application over plain HTTP must
		// never be told to upgrade every future visit to HTTPS.
		a.security.HSTS = 0
	}

	a.accessLog = middleware.AccessLog{ClientIP: a.clientIPs}

	// Page view counting. The same resolver as the access log and the rate
	// limiter decides the client address, and the dropped views are counted
	// in the registry the metrics port serves. Both an unset UMAMI_URL and
	// UMAMI_WEBSITE_ID give an inert client, so nothing is sent.
	viewsAnalytics, err := analytics.New(cfg.umami, analytics.Options{
		Hostname:   cfg.siteHost,
		Logger:     logger,
		HTTPClient: cfg.umamiHTTP,
		ClientIP:   a.clientIPs,
		OnDrop: metrics.NewCounter(registry, "analytics_views_dropped_total",
			"Page views lost to a full queue or a shutdown before they reached Umami."),
	})
	fail(err)
	a.analytics = viewsAnalytics

	if err := errors.Join(problems...); err != nil {
		_ = a.close()
		return nil, fmt.Errorf("example: build app: %w", err)
	}
	return a, nil
}

// handler builds the two chains this repository's audit of the ordering
// problem settled on: one outer chain wrapping the mux, and one route chain
// applied to every handler the mux dispatches to. See docs/concepts/govue.md
// for why a single flat chain cannot get both the access log and a
// self-answering middleware right at once.
//
// Health and metrics are not mounted here any more: see (*app).metricsPortHandler
// and docs/concepts/govue.md for why they moved to the second listener
// httpserver.RunMetrics serves them on in main.go.
func (a *app) handler() http.Handler {
	mux := http.NewServeMux()

	// route is the per-handler chain, outermost first. cors, the rate
	// limiter and the csrf protector all answer a request themselves
	// instead of calling the next handler, and that answer only carries
	// the real route label when it runs after the mux has already set
	// r.Pattern on this request: ahead of the mux, in the outer chain
	// below, the same answer would be logged and counted as "unmatched"
	// instead.
	//
	// The session middleware sits after the csrf protector, so a cookie
	// request is checked exactly as before it is read. It answers a failed
	// bearer request with 401 on every route. The csrf protector's
	// ExemptBearer lets a bearer request through only because of that: such
	// a request never authenticates by the cookie. A route mounted without
	// this chain must not sit behind the exempting protector either.
	route := func(h http.Handler) http.Handler {
		return middleware.Chain(h, a.corsMiddleware(), a.rateLimit.Middleware, a.protector.Middleware, a.sessions.Middleware)
	}

	// checked is the route chain with the stricter limit of the routes that
	// check a password. The limit sits before the CSRF protector and the
	// session, like the general one, so a refused guess costs no lookup and
	// no derivation.
	checked := func(h http.Handler) http.Handler {
		return middleware.Chain(h, a.corsMiddleware(), a.rateLimit.Middleware, a.authRateLimit.Middleware,
			a.protector.Middleware, a.sessions.Middleware)
	}
	a.mountAccounts(mux, route, checked)
	a.mountAccountPage(mux, route, checked)
	a.mountPasskeys(mux, route)
	a.mountContact(mux)
	a.mountMCP(mux)
	a.mountDevices(mux, route, checked)

	mux.Handle("GET /app", route(api.Handle(a.home)))
	mux.Handle("GET /notes", route(api.Handle(a.listNotes)))
	mux.Handle("POST /notes", route(api.Handle(a.createNote)))
	a.mountLogins(mux, route)
	mux.Handle("POST /logout", route(api.Handle(a.logout)))
	if a.site != nil {
		// The public pages. "GET /{$}" matches the root alone, so a prefixed
		// path never reaches the redirect and a crawler keeps the language
		// it asked for. Every page is an exact pattern: ServeMux then never
		// redirects between "/de/impressum" and "/de/impressum/", and a
		// path outside the sitemap falls to the catch-all below. They sit
		// in the route chain like every other handler, so the rate limiter
		// sees them and the log carries their pattern.
		mux.Handle("GET /{$}", route(a.languageRedirect))
		a.site.mount(mux, route)
	}
	if a.legal != nil {
		// /imprint, /impressum and the other legal paths redirect to the
		// page of the visitor's language. They sit outside the route chain
		// like the app association files: a public GET that needs no
		// session and no CSRF check, and the session middleware would answer
		// a bad Authorization header with 401. The outer chain still applies.
		// The configuration was checked in newApp, so an error here is a
		// programming mistake.
		if err := language.HandleLegal(mux, *a.legal, nil); err != nil {
			panic(err)
		}
	}
	if a.assoc != nil {
		// The app association files sit outside the route chain on purpose.
		// iOS and Android fetch them without a cookie and without redirects,
		// and a platform fetcher shares a few addresses, so the rate limiter
		// would refuse it. The session middleware would answer a malformed
		// Authorization header with 401, and CORS and CSRF have nothing to
		// protect on a public GET. The outer chain still applies: the
		// access log and the security headers. Both patterns are exact, so
		// the catch-all below never wins over them and ServeMux never
		// redirects a trailing slash.
		a.assoc.Handle(mux, nil)
	}
	// The catch-all. Without it an unregistered canonical path never
	// reaches a handler the route chain wraps, so it would skip the rate
	// limiter entirely and be labelled "unmatched" rather than the bounded
	// "/". A non-canonical path, one with a double slash or a "." or ".."
	// segment, never reaches this catch-all either: ServeMux answers it
	// itself with a 307 to the cleaned path, before the route chain runs,
	// so CORS, the rate limiter and the CSRF protector are all skipped for
	// that one response. That is accepted: the 307 carries no body and
	// reaches no application handler, and the client's follow-up request
	// to the canonical path does go through the chain. The logged route
	// label still names that canonical route; ServeMux sets r.Pattern
	// before it hands the request to its own redirect handler.
	mux.Handle("/", route(api.NotFoundHandler()))

	// The outer chain, outermost first. Recover sits first so it catches a
	// panic from everything below it, RequestID included. RequestID and
	// the security middleware both call (*http.Request).WithContext, which
	// returns a different *http.Request value than the one the mux
	// matched against, so both have to sit outside the metrics and access
	// log middlewares below: those two read r.Pattern, which http.ServeMux
	// sets in place on the exact request value it was handed, not on a
	// copy made afterwards.
	return middleware.Chain(mux,
		middleware.Recover(a.logger),
		middleware.RequestID(a.logger),
		a.security.Middleware,
		a.httpMetrics.Middleware,
		a.accessLog.Middleware,
		// Innermost, directly around the mux, because it reads r.Pattern
		// like the two above. It answers nothing itself and never delays a
		// response. It is the mux itself when counting is off.
		a.analytics.Middleware,
	)
}

// metricsPortHandler builds the handler httpserver.RunMetrics serves on the
// second listener, the metrics port, in main.go: the liveness and readiness probes and
// the Prometheus scrape, none of which this application's Ingress ever
// routes to. See docs/concepts/govue.md for the reasoning.
//
// The middleware here is a deliberate, short list, not the outer chain
// above with entries removed: a probe and a scrape are not browser
// traffic, so the security headers and CORS have nothing to protect; they
// are not requests a user can forge, so the CSRF protector has nothing to
// check; and a scraper polling this listener every few seconds must not be
// throttled by the rate limiter or fill the access log the way a public
// request would. a.httpMetrics.Middleware is absent too, deliberately: a
// scrape endpoint instrumenting its own hits would feed Prometheus a metric
// about scraping Prometheus, which is not a loop worth closing. Recover and
// RequestID stay, because a panic here is still worth catching and still
// worth a correlatable log line.
func (a *app) metricsPortHandler() http.Handler {
	mux := http.NewServeMux()
	a.health.Handle(mux)
	mux.Handle("GET /metrics", a.metricsHandler)

	return middleware.Chain(mux,
		middleware.Recover(a.logger),
		middleware.RequestID(a.logger),
	)
}
