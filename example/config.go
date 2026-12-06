// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/ostendorf-cloud/govue/analytics"
	"github.com/ostendorf-cloud/govue/appassoc"
	"github.com/ostendorf-cloud/govue/clientip"
	"github.com/ostendorf-cloud/govue/database"
	"github.com/ostendorf-cloud/govue/envconf"
	"github.com/ostendorf-cloud/govue/logging"
	"github.com/ostendorf-cloud/govue/oidc"
)

// minKeyBytes is the shortest decoded key config accepts for a signing
// secret, matching session.MinKeyBytes: a key shorter than this is a
// deployment mistake, not a value to run with anyway.
const minKeyBytes = 32

// config is every setting this example reads from the environment.
type config struct {
	addr        string
	metricsAddr string
	logLevel    slog.Level

	trustedProxies []netip.Prefix

	sessionKey []byte
	csrfKey    []byte

	// oidcConfigs are the identity providers, read by oidc.LoadConfigs: the
	// names in OIDC_PROVIDERS with their OIDC_<NAME>_ variables, or the single
	// provider variables OIDC_ISSUER and the others as the provider "default".
	// At least one is required. newApp adds the HTTP client and builds the set.
	oidcConfigs []oidc.ProviderConfig

	allowedOrigins []string

	// appOrigins and appSchemes are the origins of native apps and the custom
	// schemes they may use. Both are empty by default, which turns the app
	// mode of the origin and CORS handling off. They are a list of their own
	// and never mix with allowedOrigins: see newApp.
	appOrigins []string
	appSchemes []string

	rateLimitBurst int
	rateLimitPer   time.Duration

	// authRateLimitBurst and authRateLimitPer are the limit of the routes that
	// check a password: signup, login, TOTP confirmation and password change.
	// It is stricter than the general limit, because a guess costs an Argon2id
	// derivation and the hasher has one slot by default.
	authRateLimitBurst int
	authRateLimitPer   time.Duration

	// allowSignup opens the signup route. It is off by default: the example
	// keeps accounts in memory, and open registration is the application's
	// decision.
	allowSignup bool

	// passkeyRPID turns passkeys on. It is empty by default, which mounts no
	// passkey route. passkeyRPName only names the relying party and defaults
	// to "govue example". The relying party id is never
	// derived from a request's Host header, and the origins a ceremony may
	// come from are allowedOrigins, so PASSKEY_RP_ID needs ALLOWED_ORIGINS.
	passkeyRPID   string
	passkeyRPName string

	// passkeyRateLimitBurst and passkeyRateLimitPer are the limit of the
	// passkey begin and finish routes, a bucket apart from the account one.
	passkeyRateLimitBurst int
	passkeyRateLimitPer   time.Duration

	// contactKey signs the proof of work challenges of the contact form. It is
	// empty by default, and the form then answers 503 and the process still
	// starts. contactFrom and contactTo are the fixed envelope.
	contactKey  []byte
	contactFrom string
	contactTo   []string

	// mcpClientBurst and mcpGlobalBurst are the budgets of the anonymous MCP
	// endpoint: calls per minute of one client and of every client together.
	mcpClientBurst int
	mcpGlobalBurst int
	// mcpDirect says the example faces its clients with no proxy in front. It
	// is explicit: with no TRUSTED_PROXIES the example does not start unless
	// MCP_DIRECT is true.
	mcpDirect bool

	allowPlainHTTP bool

	// siteDir is the output directory of the prerender step. Empty means the
	// example serves no language pages and no redirect at /.
	siteDir string

	// database is the PostgreSQL connection, nil unless DB_HOST is set. The
	// example runs without a database. When DB_HOST is set, every DB_*
	// variable is read and checked by database.LoadConfig, verify-full
	// with DB_SSLROOTCERT by default.
	database *database.Config

	// assoc is the content of the app association files. It is empty unless
	// APPLE_APP_ID or ANDROID_PACKAGE is set, and an empty one mounts no
	// association file.
	assoc appassoc.Config

	// siteHost is the public host of the site, which analytics reports as the
	// hostname of a view.
	siteHost string

	// umami is the connection to Umami. It is the zero value, which counts
	// nothing, unless UMAMI_URL and UMAMI_WEBSITE_ID are both set.
	umami analytics.Config

	// now is the clock of the session and device stores. It is not read
	// from the environment. Nil is time.Now, and tests replace it.
	now func() time.Time

	// umamiHTTP posts the views to Umami. It is not read from the
	// environment. Nil is the default client, and tests replace it.
	umamiHTTP *http.Client

	// oidcHTTP talks to the identity provider. It is not read from the
	// environment. Nil is the default client of the oidc package, and tests
	// replace it.
	oidcHTTP *http.Client
}

// loadConfig reads every setting through envconf, so a misconfigured
// deployment reports every mistake on the first start instead of one per
// restart.
func loadConfig(getenv func(string) string) (config, error) {
	l := envconf.New(getenv)

	var problems []error
	fail := func(err error) {
		if err != nil {
			problems = append(problems, err)
		}
	}

	cfg := config{
		addr: l.String("ADDR", ":8080"),
		// Separate from addr on purpose: see (*app).metricsPortHandler and
		// docs/concepts/govue.md for why liveness, readiness and metrics
		// live on their own listener, reached only inside the cluster,
		// never through this application's Ingress. Set to "" to disable
		// it and fall back to the single listener httpserver.Run serves,
		// which is what an application that does not want this gets by
		// simply not setting METRICS_ADDR.
		metricsAddr: l.String("METRICS_ADDR", ":8081"),
	}

	level, err := logging.Level(l.String("LOG_LEVEL", "info"))
	fail(err)
	cfg.logLevel = level

	proxies, err := clientip.ParseCIDRs(l.String("TRUSTED_PROXIES", ""))
	if err != nil {
		fail(fmt.Errorf("TRUSTED_PROXIES: %w", err))
	}
	cfg.trustedProxies = proxies

	cfg.sessionKey, err = decodeKey("SESSION_KEY", l.Secret("SESSION_KEY"))
	fail(err)
	cfg.csrfKey, err = decodeKey("CSRF_KEY", l.Secret("CSRF_KEY"))
	fail(err)

	// The loader reads the environment through the same getenv. Its errors name
	// the variable and never quote a value.
	cfg.oidcConfigs, err = oidc.LoadConfigs(getenv)
	fail(err)
	if err == nil && len(cfg.oidcConfigs) == 0 {
		fail(fmt.Errorf("%s: list at least one provider, or set OIDC_ISSUER, OIDC_CLIENT_ID and OIDC_CLIENT_SECRET", oidc.EnvProviders))
	}

	cfg.allowedOrigins = l.List("ALLOWED_ORIGINS")
	// Off by default. APP_ORIGINS lists exact origins of a native app, such as
	// capacitor://localhost or https://localhost. A custom scheme is allowed
	// only when APP_SCHEMES names it, one scheme at a time, never a pattern.
	// The values are checked by middleware.NewAppOrigins in newApp.
	cfg.appOrigins = l.List("APP_ORIGINS")
	cfg.appSchemes = l.List("APP_SCHEMES")

	cfg.rateLimitBurst = l.Int("RATE_LIMIT_BURST", 20, 0, 100_000)
	cfg.rateLimitPer = l.Duration("RATE_LIMIT_PER", time.Minute, time.Second, time.Hour)

	cfg.authRateLimitBurst = l.Int("AUTH_RATE_LIMIT_BURST", 5, 0, 1000)
	cfg.authRateLimitPer = l.Duration("AUTH_RATE_LIMIT_PER", time.Minute, time.Second, time.Hour)
	cfg.allowSignup = l.Bool("ALLOW_SIGNUP", false)

	// Off by default. PASSKEY_RP_ID is the application's own host, such as
	// app.example.com, and cannot change later without losing every passkey.
	// The origins are ALLOWED_ORIGINS. passkey.New checks both in newApp.
	cfg.passkeyRPID = l.String("PASSKEY_RP_ID", "")
	cfg.passkeyRPName = l.String("PASSKEY_RP_NAME", "govue example")
	cfg.passkeyRateLimitBurst = l.Int("PASSKEY_RATE_LIMIT_BURST", 10, 0, 100_000)
	cfg.passkeyRateLimitPer = l.Duration("PASSKEY_RATE_LIMIT_PER", time.Minute, time.Second, time.Hour)
	if cfg.passkeyRPID != "" && len(cfg.allowedOrigins) == 0 {
		fail(errors.New("PASSKEY_RP_ID: needs ALLOWED_ORIGINS, the origins a passkey ceremony may come from"))
	}

	// Optional. CONTACT_POW_KEY or CONTACT_POW_KEY_FILE is a hex key of at least
	// 32 bytes. Unset means the contact form answers 503 until it is set.
	cfg.contactKey, err = decodeKey("CONTACT_POW_KEY", l.SecretOrFile("CONTACT_POW_KEY"))
	fail(err)
	cfg.contactFrom = l.String("CONTACT_FROM", "Example <noreply@example.test>")
	cfg.contactTo = l.List("CONTACT_TO")
	if len(cfg.contactTo) == 0 {
		cfg.contactTo = []string{"owner@example.test"}
	}

	// The budgets of the anonymous MCP endpoint, per minute. The guard has no
	// default for either, so the example sets them here.
	cfg.mcpClientBurst = l.Int("MCP_CLIENT_BURST", 30, 1, 100_000)
	cfg.mcpGlobalBurst = l.Int("MCP_GLOBAL_BURST", 300, 1, 1_000_000)

	// The guard keys its budgets by client address, so it must know whether a
	// proxy stands in front. No implicit choice: a deployment behind a proxy
	// that forgets TRUSTED_PROXIES would give every client one key. The names
	// of the variables are in the errors, never their values.
	cfg.mcpDirect = l.Bool("MCP_DIRECT", false)
	switch {
	case len(cfg.trustedProxies) == 0 && !cfg.mcpDirect:
		fail(errors.New("TRUSTED_PROXIES or MCP_DIRECT=true is required, the MCP endpoint must know whether a proxy stands in front"))
	case len(cfg.trustedProxies) > 0 && cfg.mcpDirect:
		fail(errors.New("TRUSTED_PROXIES and MCP_DIRECT exclude each other"))
	}

	cfg.allowPlainHTTP = l.Bool("ALLOW_PLAIN_HTTP", false)

	cfg.siteDir = l.String("SITE_DIR", "")

	cfg.assoc, err = loadAssoc(l)
	fail(err)

	if l.String(database.EnvHost, "") != "" {
		db, err := database.LoadConfig(getenv)
		fail(err)
		cfg.database = &db
	}

	// Page view counting is off unless UMAMI_URL and UMAMI_WEBSITE_ID are
	// both set. LoadConfig reports every problem with the four UMAMI_
	// variables at once, and a half set pair is one of them.
	cfg.siteHost = l.String("SITE_HOST", "localhost")
	cfg.umami, err = analytics.LoadConfig(getenv)
	fail(err)

	if err := errors.Join(append(problems, l.Err())...); err != nil {
		return config{}, fmt.Errorf("example: load config: %w", err)
	}
	return cfg, nil
}

// loadAssoc reads the app association settings. Both files are off by
// default. The example takes one app per platform, a product with more fills
// appassoc.Config itself. The values are checked by appassoc.New in newApp.
//
//	APPLE_APP_ID            TeamID.BundleID, turns the Apple file on
//	APPLE_APP_PATHS         comma separated path patterns the app opens
//	APPLE_APP_EXCLUDE_PATHS comma separated patterns it does not open
//	APPLE_WEBCREDENTIALS    true lists the app under webcredentials. With no
//	                        path set it is the only entry, a passkey only file
//	ANDROID_PACKAGE         application id, turns the Android file on
//	ANDROID_CERT_SHA256     comma separated SHA-256 certificate fingerprints
//	ANDROID_LOGIN_CREDS     true adds get_login_creds
func loadAssoc(l *envconf.Loader) (appassoc.Config, error) {
	var cfg appassoc.Config

	if id := l.String("APPLE_APP_ID", ""); id != "" {
		team, bundle, ok := strings.Cut(id, ".")
		if !ok {
			return appassoc.Config{}, errors.New("APPLE_APP_ID: must be TeamID.BundleID")
		}
		appleID := appassoc.AppleID{TeamID: team, BundleID: bundle}
		paths := l.List("APPLE_APP_PATHS")
		excluded := l.List("APPLE_APP_EXCLUDE_PATHS")
		webCredentials := l.Bool("APPLE_WEBCREDENTIALS", false)
		// No paths at all with webcredentials on is the passkey only file:
		// no applinks entry. Any path or exclusion keeps the applinks entry,
		// and an entry without a path is then refused by appassoc.New.
		if len(paths) > 0 || len(excluded) > 0 || !webCredentials {
			cfg.Apple.AppLinks = []appassoc.AppleApp{{AppleID: appleID, Paths: paths, ExcludePaths: excluded}}
		}
		if webCredentials {
			cfg.Apple.WebCredentials = []appassoc.AppleID{appleID}
		}
	}

	if pkg := l.String("ANDROID_PACKAGE", ""); pkg != "" {
		app := appassoc.AndroidApp{PackageName: pkg, Fingerprints: l.List("ANDROID_CERT_SHA256")}
		if l.Bool("ANDROID_LOGIN_CREDS", false) {
			app.Relations = []appassoc.Relation{appassoc.RelationHandleAllURLs, appassoc.RelationGetLoginCreds}
		}
		cfg.Android.Apps = []appassoc.AndroidApp{app}
	}
	return cfg, nil
}

// decodeKey decodes raw as hex and checks its length. An empty raw means
// envconf.Secret already recorded why: a missing variable or an unreadable
// file. Reporting it a second time here would only repeat the same problem
// under a different message.
func decodeKey(name, raw string) ([]byte, error) {
	if raw == "" {
		return nil, nil //nolint:nilnil // envconf.Secret already recorded the problem for an empty value
	}
	// The error of hex.DecodeString names the offending character, so it is
	// not wrapped: error text must not carry the raw value of a variable.
	key, err := hex.DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: is not valid hex, expected at least %d bytes (%d hex characters)",
			name, minKeyBytes, 2*minKeyBytes)
	}
	if len(key) < minKeyBytes {
		return nil, fmt.Errorf("%s: decodes to %d bytes, at least %d are required", name, len(key), minKeyBytes)
	}
	return key, nil
}
