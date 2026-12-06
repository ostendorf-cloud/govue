// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"os"

	"github.com/ostendorf-cloud/govue/analytics"
	"github.com/ostendorf-cloud/govue/clientip"
	"github.com/ostendorf-cloud/govue/envconf"
	"github.com/ostendorf-cloud/govue/frontend"
	"github.com/ostendorf-cloud/govue/language"
	"github.com/ostendorf-cloud/govue/logging"
	"github.com/ostendorf-cloud/govue/middleware"
	"github.com/ostendorf-cloud/govue/operator"
)

// frontendCommand is the first argument that runs the example as the
// frontend image of a split site: `example frontend`. Without it the example
// runs as one server with the API, as before.
const frontendCommand = "frontend"

// frontendConfig is what the frontend image reads from the environment. It
// needs no key, no identity provider and no database: it serves the build
// and nothing else.
type frontendConfig struct {
	addr           string
	metricsAddr    string
	logLevel       slog.Level
	trustedProxies []netip.Prefix
	allowPlainHTTP bool
	// siteDir is the build: Vite's dist with the prerender written into it.
	siteDir string
	// siteHost and umami count page views, as the one server does. Counting
	// is off unless UMAMI_URL and UMAMI_WEBSITE_ID are both set.
	siteHost string
	umami    analytics.Config
	// umamiHTTP posts the views. It is not read from the environment. Nil
	// is the default client, and tests replace it.
	umamiHTTP *http.Client
	// development and devAPIProxy run the frontend and the API images on
	// one origin in a compose stack: /api/ goes to the API container. Both
	// are off unless DEVELOPMENT=true and DEV_API_PROXY are set.
	development bool
	devAPIProxy string
	// devAPITransport reaches the API. It is not read from the environment.
	// Nil is the package default, and tests answer in memory.
	devAPITransport http.RoundTripper
	// operator is the operator of the imprint and the privacy page, nil
	// unless OPERATOR_PAGES=true. The placeholder pages of web/example carry
	// the operator tokens only when they were prerendered with the same
	// switch, so the example leaves it off by default.
	operator *operator.Operator
}

// operatorPlaceholder is the token a page carries as the content of a meta
// tag, for example <meta name="operator" content="__GOVUE_EXAMPLE_OPERATOR__">.
// newFrontend replaces it in the imprint and the privacy page of every
// language with the operator as escaped JSON.
const operatorPlaceholder = "__GOVUE_EXAMPLE_OPERATOR__"

// operatorTokenPrefix starts every token operator.Fill replaces in the text
// of a page, such as __GOVUE_OPERATOR_NAME__.
const operatorTokenPrefix = "__GOVUE_OPERATOR_"

// refuseUnfilledOperator refuses a build whose imprint or privacy page
// carries an operator token or the placeholder while OPERATOR_PAGES is off: a
// visitor would read the raw token. A missing file is left to frontend.New,
// which names it.
func refuseUnfilledOperator(build fs.FS) error {
	for _, name := range operatorFiles() {
		raw, err := fs.ReadFile(build, name)
		if err != nil {
			continue
		}
		if bytes.Contains(raw, []byte(operatorTokenPrefix)) || bytes.Contains(raw, []byte(operatorPlaceholder)) {
			return fmt.Errorf("example: frontend: %s carries the operator tokens, set OPERATOR_PAGES=true or prerender without it", name)
		}
	}
	return nil
}

// operatorFiles are the prerendered files that carry operatorPlaceholder.
func operatorFiles() []string {
	var files []string
	for _, code := range siteLanguages {
		for _, page := range []string{"imprint", "privacy"} {
			files = append(files, code+"/"+page+"/index.html")
		}
	}
	return files
}

// loadFrontendConfig reads ADDR, METRICS_ADDR, LOG_LEVEL, TRUSTED_PROXIES,
// ALLOW_PLAIN_HTTP, SITE_HOST, the UMAMI_ variables, DEVELOPMENT,
// DEV_API_PROXY, OPERATOR_PAGES with the OPERATOR_ variables it requires and
// SITE_DIR, which is required here.
func loadFrontendConfig(getenv func(string) string) (frontendConfig, error) {
	l := envconf.New(getenv)
	var problems []error
	cfg := frontendConfig{
		addr:        l.String("ADDR", ":8080"),
		metricsAddr: l.String("METRICS_ADDR", ":8081"),
		siteDir:     l.Required("SITE_DIR"),
	}
	level, err := logging.Level(l.String("LOG_LEVEL", "info"))
	if err != nil {
		problems = append(problems, err)
	}
	cfg.logLevel = level
	proxies, err := clientip.ParseCIDRs(l.String("TRUSTED_PROXIES", ""))
	if err != nil {
		problems = append(problems, fmt.Errorf("TRUSTED_PROXIES: %w", err))
	}
	cfg.trustedProxies = proxies
	cfg.allowPlainHTTP = l.Bool("ALLOW_PLAIN_HTTP", false)
	cfg.siteHost = l.String("SITE_HOST", "localhost")
	// The example reads the development flag from the environment, the
	// package never does. frontend.New checks the URL.
	cfg.development = l.Bool("DEVELOPMENT", false)
	cfg.devAPIProxy = l.String("DEV_API_PROXY", "")
	cfg.umami, err = analytics.LoadConfig(getenv)
	if err != nil {
		problems = append(problems, err)
	}
	// With OPERATOR_PAGES=true the OPERATOR_ variables are required and
	// operator.Load reports every missing one by name, never by value.
	if l.Bool("OPERATOR_PAGES", false) {
		op, err := operator.Load(getenv)
		if err != nil {
			problems = append(problems, err)
		} else {
			cfg.operator = &op
		}
	}
	if cfg.metricsAddr == "" {
		problems = append(problems, errors.New("METRICS_ADDR: must not be empty, the probes and the metrics live there"))
	}
	if err := errors.Join(append(problems, l.Err())...); err != nil {
		return frontendConfig{}, fmt.Errorf("example: load frontend config: %w", err)
	}
	return cfg, nil
}

// newFrontend builds the frontend server from the build in cfg.siteDir.
// frontend.New reads the whole build at startup, so the directory is closed
// again before this returns.
func newFrontend(cfg frontendConfig, logger *slog.Logger) (*frontend.Server, error) {
	// OpenRoot, not DirFS: a symbolic link out of the directory is refused.
	root, err := os.OpenRoot(cfg.siteDir)
	if err != nil {
		return nil, siteDirFailure(err)
	}
	defer func() { _ = root.Close() }()

	build := root.FS()
	if cfg.operator != nil {
		// Both read the named files now, so the root may close after New.
		// Inject fills the meta tag the page script reads, Fill the text a
		// visitor without JavaScript reads.
		build, err = cfg.operator.Inject(build, operatorPlaceholder, operatorFiles()...)
		if err != nil {
			return nil, fmt.Errorf("example: frontend: %w", err)
		}
		build, err = cfg.operator.Fill(build, operatorFiles()...)
		if err != nil {
			return nil, fmt.Errorf("example: frontend: %w", err)
		}
	} else if err := refuseUnfilledOperator(build); err != nil {
		return nil, err
	}

	security := middleware.DefaultSecurity()
	if cfg.allowPlainHTTP {
		// A browser that reached this server over plain HTTP must never be
		// told to upgrade every future visit to HTTPS.
		security.HSTS = 0
	}
	resolver := clientip.NewResolver(cfg.trustedProxies)
	// The same counting as the one server: the trusted proxy resolver, the
	// masked address. frontend registers the drop counter itself, so there
	// is no OnDrop here, and Run closes the client.
	views, err := analytics.New(cfg.umami, analytics.Options{
		Hostname:   cfg.siteHost,
		Logger:     logger,
		HTTPClient: cfg.umamiHTTP,
		ClientIP:   resolver,
	})
	if err != nil {
		return nil, fmt.Errorf("example: frontend: %w", err)
	}
	s, err := frontend.New(frontend.Config{
		Build:      build,
		Language:   language.Config{Languages: siteLanguages},
		ThemeColor: themeColor,
		Security:   &security,
		ClientIP:   resolver,
		Analytics:  views,
		Logger:     logger,

		Development:     cfg.development,
		DevAPIProxy:     cfg.devAPIProxy,
		DevAPITransport: cfg.devAPITransport,
	})
	if err != nil {
		// Nothing was served, so nothing is queued.
		_ = views.Close(context.Background())
		return nil, fmt.Errorf("example: frontend: %w", err)
	}
	return s, nil
}

// runFrontend runs the example as the frontend image until ctx is
// cancelled: the public listener on ADDR, the probes and the metrics on
// METRICS_ADDR.
func runFrontend(ctx context.Context, getenv func(string) string) error {
	cfg, err := loadFrontendConfig(getenv)
	if err != nil {
		return err
	}
	logger := logging.New(os.Stdout, cfg.logLevel)
	s, err := newFrontend(cfg, logger)
	if err != nil {
		return err
	}
	return s.Run(ctx, cfg.addr, cfg.metricsAddr)
}
