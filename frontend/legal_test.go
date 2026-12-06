// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package frontend_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/clientip"
	"github.com/ostendorf-cloud/govue/frontend"
	"github.com/ostendorf-cloud/govue/language"
	"github.com/ostendorf-cloud/govue/middleware"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// legalMode builds the handler of one mode of the frontend server with the
// legal redirects of a site with terms, so one table can be run against both.
type legalMode struct {
	name string
	// handler returns the public handler. tune changes the configuration
	// before New.
	handler func(t *testing.T, tune func(*frontend.Config)) http.Handler
}

func legalModes() []legalMode {
	return []legalMode{
		{"prerendered", func(t *testing.T, tune func(*frontend.Config)) http.Handler {
			t.Helper()
			cfg := testConfig(buildOf(append([]string{"/terms"}, routes...)), io.Discard)
			if tune != nil {
				tune(&cfg)
			}
			s, err := frontend.New(cfg)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			return s.Handler()
		}},
		{"app", func(t *testing.T, tune func(*frontend.Config)) http.Handler {
			t.Helper()
			return newApp(t, func(c *frontend.Config) {
				c.App.Legal = &language.LegalConfig{Terms: true}
				if tune != nil {
					tune(c)
				}
			}).Handler()
		}},
	}
}

// legalAlias is one path of the legal redirect set with its target for a
// visitor with no cookie and no Accept-Language, and with Accept-Language: en.
type legalAlias struct {
	path string
	want string
	// wantEnglish is the target for a visitor who asks for English. It is the
	// German page for an alias, which ignores the visitor.
	wantEnglish string
	varies      bool
}

var legalAliases = []legalAlias{
	{"/imprint", "/de/imprint", "/en/imprint", true},
	{"/privacy", "/de/privacy", "/en/privacy", true},
	{"/terms", "/de/terms", "/en/terms", true},
	{"/impressum", "/de/imprint", "/de/imprint", false},
	{"/datenschutz", "/de/privacy", "/de/privacy", false},
	{"/datenschutzerklaerung", "/de/privacy", "/de/privacy", false},
	{"/agb", "/de/terms", "/de/terms", false},
}

// requireSecurityHeaders fails when res lacks what govue's chain adds to every
// answer, a redirect and a 404 included.
func requireSecurityHeaders(t *testing.T, label string, res *http.Response) {
	t.Helper()
	for name, want := range map[string]string{
		"Strict-Transport-Security": "max-age=31536000; includeSubDomains; preload",
		"X-Content-Type-Options":    "nosniff",
		"X-Frame-Options":           "DENY",
		"Referrer-Policy":           "strict-origin-when-cross-origin",
	} {
		if got := res.Header.Get(name); got != want {
			t.Errorf("%s: %s = %q, want %q", label, name, got, want)
		}
	}
	if res.Header.Get("Content-Security-Policy") == "" || res.Header.Get("X-Request-Id") == "" {
		t.Errorf("%s: no Content-Security-Policy or X-Request-Id: %v", label, res.Header)
	}
	if res.Header.Get("Set-Cookie") != "" {
		t.Errorf("%s: sets a cookie", label)
	}
}

// TestLegalAliasesRedirectInBothModes runs every alias and every redirect of
// language.HandleLegal against the prerendered site and the app, with the
// slash form, both methods and both language orders.
func TestLegalAliasesRedirectInBothModes(t *testing.T) {
	t.Parallel()
	for _, mode := range legalModes() {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			h := mode.handler(t, nil)
			for _, alias := range legalAliases {
				for _, path := range []string{alias.path, alias.path + "/"} {
					for _, method := range []string{http.MethodGet, http.MethodHead} {
						for accept, want := range map[string]string{"": alias.want, "en": alias.wantEnglish} {
							label := method + " " + path + " Accept-Language " + accept
							header := http.Header{}
							if accept != "" {
								header.Set("Accept-Language", accept)
							}
							res := do(t, h, method, path, header)
							if got := body(t, res); got != "" {
								t.Errorf("%s: body = %q, want none", label, got)
							}
							if res.StatusCode != http.StatusFound || res.Header.Get("Location") != want {
								t.Errorf("%s: %d to %q, want 302 to %q", label, res.StatusCode, res.Header.Get("Location"), want)
							}
							if res.Header.Get("Cache-Control") != "no-store" {
								t.Errorf("%s: Cache-Control = %q, want no-store", label, res.Header.Get("Cache-Control"))
							}
							vary := strings.Join(res.Header.Values("Vary"), ",")
							if alias.varies != strings.Contains(vary, "Accept-Language") {
								t.Errorf("%s: Vary = %q, want Accept-Language %v", label, vary, alias.varies)
							}
							requireSecurityHeaders(t, label, res)
						}
					}
				}
			}
		})
	}
}

// TestLegalRedirectsFollowTheCookieBeforeTheHeader pins the language order of
// the app, the same as the prerendered site's.
func TestLegalRedirectsFollowTheCookieBeforeTheHeader(t *testing.T) {
	t.Parallel()
	for _, mode := range legalModes() {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			h := mode.handler(t, nil)
			for _, tt := range []struct{ cookie, accept, want string }{
				{"govue-language=en", "de", "/en/privacy"},
				{"govue-language=de", "en", "/de/privacy"},
				{"govue-language=fr", "en", "/en/privacy"},
				{"", "en-GB,en;q=0.9", "/en/privacy"},
				{"", "fr", "/de/privacy"},
				{"", "", "/de/privacy"},
			} {
				header := http.Header{}
				if tt.cookie != "" {
					header.Set("Cookie", tt.cookie)
				}
				if tt.accept != "" {
					header.Set("Accept-Language", tt.accept)
				}
				res := do(t, h, http.MethodGet, "/privacy", header)
				if res.Header.Get("Location") != tt.want {
					t.Errorf("cookie %q, Accept-Language %q: Location = %q, want %q",
						tt.cookie, tt.accept, res.Header.Get("Location"), tt.want)
				}
			}
		})
	}
}

// TestLegalRedirectsAnswerOtherMethodsWith405 pins the method rule, with the
// security headers on the 405.
func TestLegalRedirectsAnswerOtherMethodsWith405(t *testing.T) {
	t.Parallel()
	for _, mode := range legalModes() {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			h := mode.handler(t, nil)
			for _, alias := range legalAliases {
				for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
					label := method + " " + alias.path
					res := do(t, h, method, alias.path, nil)
					_ = body(t, res)
					if res.StatusCode != http.StatusMethodNotAllowed || res.Header.Get("Allow") != "GET, HEAD" {
						t.Errorf("%s: %d, Allow %q, want 405 with GET, HEAD", label, res.StatusCode, res.Header.Get("Allow"))
					}
					if res.Header.Get("Location") != "" {
						t.Errorf("%s: Location = %q", label, res.Header.Get("Location"))
					}
					requireSecurityHeaders(t, label, res)
				}
			}
		})
	}
}

// TestLegalTermsAreOptInInAppMode pins the zero value of LegalConfig: without
// Terms the terms paths are no redirect, the app's router owns them.
func TestLegalTermsAreOptInInAppMode(t *testing.T) {
	t.Parallel()
	h := newApp(t, func(c *frontend.Config) { c.App.Legal = &language.LegalConfig{} }).Handler()
	for _, path := range []string{"/terms", "/terms/", "/agb", "/agb/"} {
		res := do(t, h, http.MethodGet, path, nil)
		if got := body(t, res); res.StatusCode != http.StatusOK || got != appIndex || res.Header.Get("Location") != "" {
			t.Errorf("%s without Terms: status %d, Location %q, want index.html", path, res.StatusCode, res.Header.Get("Location"))
		}
	}
	for _, path := range []string{"/imprint", "/impressum", "/privacy", "/datenschutz", "/datenschutzerklaerung"} {
		if res := do(t, h, http.MethodGet, path, nil); res.StatusCode != http.StatusFound {
			t.Errorf("%s: status = %d, want 302", path, res.StatusCode)
		}
	}
}

// TestAppWithoutLegalServesTheLegalPathsAsRoutes pins the default: nothing is
// redirected unless Legal is set.
func TestAppWithoutLegalServesTheLegalPathsAsRoutes(t *testing.T) {
	t.Parallel()
	h := newApp(t, nil).Handler()
	for _, alias := range legalAliases {
		res := do(t, h, http.MethodGet, alias.path, nil)
		if got := body(t, res); res.StatusCode != http.StatusOK || got != appIndex || res.Header.Get("Location") != "" {
			t.Errorf("%s: status %d, Location %q, want index.html", alias.path, res.StatusCode, res.Header.Get("Location"))
		}
	}
}

// TestLegalRedirectsKeepTheAppsOtherPaths pins what the redirects do not
// own: a page of the app next to a legal path, the prefixed page and a
// case variant stay with the router.
func TestLegalRedirectsKeepTheAppsOtherPaths(t *testing.T) {
	t.Parallel()
	h := newApp(t, func(c *frontend.Config) { c.App.Legal = &language.LegalConfig{Terms: true} }).Handler()
	for _, path := range []string{
		"/de/imprint", "/en/privacy", "/imprint/x", "/Imprint", "/IMPRESSUM", "/imprints", "/documents/42",
	} {
		res := do(t, h, http.MethodGet, path, nil)
		if got := body(t, res); res.StatusCode != http.StatusOK || got != appIndex || res.Header.Get("Location") != "" {
			t.Errorf("%s: status %d, Location %q, want index.html", path, res.StatusCode, res.Header.Get("Location"))
		}
	}
}

// TestLegalRedirectsAnswerAnUncleanPathInsideTheChain pins that no redirect
// is made for an unclean path by the mux. A mux cleans such a path with its
// own 307 and no security headers. govue answers 404 before routing, through
// the security headers, so the answer has no Location and carries them.
func TestLegalRedirectsAnswerAnUncleanPathInsideTheChain(t *testing.T) {
	t.Parallel()
	targets := []string{
		"//imprint", "//agb", "/imprint//", "/impressum//", "/./imprint", "/x/../imprint", "/imprint/.", "/impressum/..",
		"/%2e/imprint", "/%2E%2E/imprint", "/imprint%2f", "/%2fimprint", "/imprint%5c", "/imprint%00", "/imprint%25",
		"//evil.example/imprint", "/.//imprint", "/a/..//privacy",
	}
	for _, mode := range legalModes() {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			h := mode.handler(t, nil)
			for _, target := range targets {
				res := do(t, h, http.MethodGet, target, nil)
				_ = body(t, res)
				if res.StatusCode != http.StatusNotFound || res.Header.Get("Location") != "" {
					t.Errorf("%s: status %d, Location %q, want 404 without Location", target, res.StatusCode, res.Header.Get("Location"))
				}
				requireSecurityHeaders(t, target, res)
			}
		})
	}
}

// TestLegalRedirectsShareTheRateLimit pins that a redirect counts against the
// limit like every other route and is refused with a 429 once it is spent.
func TestLegalRedirectsShareTheRateLimit(t *testing.T) {
	t.Parallel()
	for _, mode := range legalModes() {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			limit, err := middleware.NewRateLimit(middleware.RateLimitConfig{
				Limiter:  ratelimit.New(1, time.Hour, 100),
				ClientIP: clientip.NewResolver(nil),
			})
			if err != nil {
				t.Fatal(err)
			}
			h := mode.handler(t, func(c *frontend.Config) { c.RateLimit = limit })
			// The first request spends the one token, whatever it asks for.
			_ = body(t, do(t, h, http.MethodGet, "/robots.txt", nil))
			for _, alias := range legalAliases {
				res := do(t, h, http.MethodGet, alias.path, nil)
				_ = body(t, res)
				if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Location") != "" {
					t.Errorf("%s after the burst: status %d, Location %q, want 429", alias.path, res.StatusCode,
						res.Header.Get("Location"))
				}
				requireSecurityHeaders(t, alias.path, res)
			}
		})
	}
}

// TestAppLegalRedirectsCarryThePatternInLogAndMetrics pins that the redirect
// is logged and counted by its pattern, never by its path or query.
func TestAppLegalRedirectsCarryThePatternInLogAndMetrics(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	cfg := appConfig(appBuildOf(), &logs)
	cfg.App.Legal = &language.LegalConfig{Terms: true}
	s, err := frontend.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_ = body(t, do(t, s.Handler(), http.MethodGet, "/impressum?token=abc-4711-secret", nil))
	var routes []any
	for _, raw := range bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n")) {
		var entry map[string]any
		if json.Unmarshal(raw, &entry) == nil && entry["route"] != nil {
			routes = append(routes, entry["route"])
		}
	}
	if len(routes) != 1 || routes[0] != "GET /impressum" {
		t.Errorf("routes = %v, want GET /impressum", routes)
	}
	if strings.Contains(logs.String(), "abc-4711-secret") {
		t.Errorf("the log holds the query:\n%s", logs.String())
	}
	scrape := body(t, do(t, s.MetricsHandler(), http.MethodGet, "/metrics", nil))
	if !strings.Contains(scrape, `route="GET /impressum"`) || strings.Contains(scrape, "abc-4711-secret") {
		t.Errorf("the metrics do not count the redirect by its pattern:\n%s", scrape)
	}
}

// TestAppLegalRefusesWhatItCannotServe pins the start errors of
// AppConfig.Legal.
func TestAppLegalRefusesWhatItCannotServe(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		legal  *language.LegalConfig
		reserv []string
		want   string
	}{
		{
			"no German", &language.LegalConfig{Config: language.Config{Languages: []string{"en"}, Default: "en"}}, nil,
			"Config.App.Legal: language: invalid config",
		},
		{
			"bad cookie", &language.LegalConfig{Config: language.Config{Cookie: "a b"}}, nil,
			"Config.App.Legal: language: invalid config",
		},
		{
			"imprint under a reserved prefix", &language.LegalConfig{},
			[]string{"/imprint/"},
			"Config.App.Legal serves /imprint, which lies under a reserved prefix",
		},
		{
			"alias under a reserved prefix", &language.LegalConfig{Terms: true},
			[]string{"/agb/"},
			"Config.App.Legal serves /agb, which lies under a reserved prefix",
		},
		{
			"terms only reserved with Terms", &language.LegalConfig{Terms: true},
			[]string{"/terms/"},
			"Config.App.Legal serves /terms, which lies under a reserved prefix",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := appConfig(appBuildOf(), io.Discard)
			cfg.App.Legal = tt.legal
			cfg.App.ReservedPrefixes = tt.reserv
			_, err := frontend.New(cfg)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want %q", err, tt.want)
			}
		})
	}
	// Without Terms the terms path is no legal path, a prefix may reserve it.
	cfg := appConfig(appBuildOf(), io.Discard)
	cfg.App.Legal = &language.LegalConfig{}
	cfg.App.ReservedPrefixes = []string{"/terms/"}
	if _, err := frontend.New(cfg); err != nil {
		t.Errorf("a reserved /terms/ without Terms: %v", err)
	}
}

const landing = "https://example.com"

// landingApp builds an app that sends every legal path to landing.
func landingApp(t *testing.T, tune func(*frontend.Config)) *frontend.Server {
	t.Helper()
	return newApp(t, func(c *frontend.Config) {
		c.App.Legal = &language.LegalConfig{Terms: true, Origin: landing}
		if tune != nil {
			tune(c)
		}
	})
}

// TestAppLandingRedirectsEveryLegalPathToTheOrigin pins the absolute Location
// of the aliases and the locale forms, and that the app's router owns none of
// them.
func TestAppLandingRedirectsEveryLegalPathToTheOrigin(t *testing.T) {
	t.Parallel()
	h := landingApp(t, nil).Handler()
	tests := []struct{ path, accept, want string }{
		{"/imprint", "", landing + "/de/imprint"},
		{"/imprint", "en", landing + "/en/imprint"},
		{"/privacy/", "en", landing + "/en/privacy"},
		{"/terms", "en", landing + "/en/terms"},
		{"/impressum", "en", landing + "/de/imprint"},
		{"/datenschutz", "en", landing + "/de/privacy"},
		{"/datenschutzerklaerung/", "", landing + "/de/privacy"},
		{"/agb", "en", landing + "/de/terms"},
		{"/de/imprint", "en", landing + "/de/imprint"},
		{"/en/imprint", "de", landing + "/en/imprint"},
		{"/de/privacy/", "en", landing + "/de/privacy"},
		{"/en/privacy", "", landing + "/en/privacy"},
		{"/de/terms", "en", landing + "/de/terms"},
		{"/en/terms/", "", landing + "/en/terms"},
	}
	for _, tt := range tests {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			label := method + " " + tt.path
			header := http.Header{}
			if tt.accept != "" {
				header.Set("Accept-Language", tt.accept)
			}
			res := do(t, h, method, tt.path, header)
			if got := body(t, res); got != "" {
				t.Errorf("%s: body = %q", label, got)
			}
			if res.StatusCode != http.StatusFound || res.Header.Get("Location") != tt.want {
				t.Errorf("%s: %d to %q, want 302 to %q", label, res.StatusCode, res.Header.Get("Location"), tt.want)
			}
			if res.Header.Get("Cache-Control") != "no-store" {
				t.Errorf("%s: Cache-Control = %q", label, res.Header.Get("Cache-Control"))
			}
			requireSecurityHeaders(t, label, res)
		}
		res := do(t, h, http.MethodPost, tt.path, nil)
		_ = body(t, res)
		if res.StatusCode != http.StatusMethodNotAllowed || res.Header.Get("Allow") != "GET, HEAD" {
			t.Errorf("POST %s: %d, Allow %q", tt.path, res.StatusCode, res.Header.Get("Allow"))
		}
		requireSecurityHeaders(t, "POST "+tt.path, res)
	}
	// What is no legal path stays the app's.
	for _, path := range []string{"/", "/fr/imprint", "/de/other", "/de/imprint/x", "/Imprint", "/documents/42"} {
		res := do(t, h, http.MethodGet, path, nil)
		if got := body(t, res); res.StatusCode != http.StatusOK || got != appIndex {
			t.Errorf("%s: status %d, want index.html", path, res.StatusCode)
		}
	}
}

// TestAppLandingNeverTakesTheTargetFromTheRequest feeds hostile input and
// expects the Location to hold the configured origin only.
func TestAppLandingNeverTakesTheTargetFromTheRequest(t *testing.T) {
	t.Parallel()
	h := landingApp(t, nil).Handler()
	for _, path := range []string{"/imprint", "/impressum", "/en/privacy", "/agb"} {
		header := http.Header{}
		header.Set("Accept-Language", "en, //evil.example;q=0.9")
		header.Set("Cookie", "govue-language=https://evil.example")
		header.Set("X-Forwarded-Host", "evil.example")
		header.Set("X-Forwarded-Proto", "http")
		header.Set("Referer", "https://evil.example/")
		header.Set("Origin", "https://evil.example")
		res := do(t, h, http.MethodGet, path+"?next=https://evil.example&url=//evil.example", header)
		_ = body(t, res)
		loc := res.Header.Get("Location")
		if !strings.HasPrefix(loc, landing+"/") || strings.ContainsAny(loc, "?#\\") || strings.Contains(loc, "evil") {
			t.Errorf("%s: Location = %q", path, loc)
		}
	}
}

// TestAppLandingAnswersAnUncleanPathInsideTheChain pins the answer for an
// unclean path with an origin set: a 404 with the security headers, never a
// redirect of the mux and never a Location.
func TestAppLandingAnswersAnUncleanPathInsideTheChain(t *testing.T) {
	t.Parallel()
	h := landingApp(t, nil).Handler()
	for _, target := range []string{
		"//imprint", "//en/imprint", "/en//imprint", "/en/imprint//", "/./en/imprint", "/en/../imprint",
		"/en/./privacy", "/impressum/.", "//evil.example/imprint", "/en%2fimprint", "/%2e%2e/de/imprint",
	} {
		res := do(t, h, http.MethodGet, target, nil)
		_ = body(t, res)
		if res.StatusCode != http.StatusNotFound || res.Header.Get("Location") != "" {
			t.Errorf("%s: status %d, Location %q, want 404 without Location", target, res.StatusCode, res.Header.Get("Location"))
		}
		requireSecurityHeaders(t, target, res)
	}
}

// TestAppLandingKeepsTheRateLimit pins that the locale forms count against
// the limit, like every other route.
func TestAppLandingKeepsTheRateLimit(t *testing.T) {
	t.Parallel()
	limit, err := middleware.NewRateLimit(middleware.RateLimitConfig{
		Limiter:  ratelimit.New(1, time.Hour, 100),
		ClientIP: clientip.NewResolver(nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	h := landingApp(t, func(c *frontend.Config) { c.RateLimit = limit }).Handler()
	_ = body(t, do(t, h, http.MethodGet, "/robots.txt", nil))
	for _, path := range []string{"/imprint", "/impressum", "/agb", "/de/imprint", "/en/privacy", "/en/terms"} {
		res := do(t, h, http.MethodGet, path, nil)
		_ = body(t, res)
		if res.StatusCode != http.StatusTooManyRequests || res.Header.Get("Location") != "" {
			t.Errorf("%s after the burst: status %d, Location %q, want 429", path, res.StatusCode, res.Header.Get("Location"))
		}
		requireSecurityHeaders(t, path, res)
	}
}

// TestAppLandingCarriesThePatternInLogAndMetrics pins the pattern of a locale
// form redirect, and that the query reaches neither.
func TestAppLandingCarriesThePatternInLogAndMetrics(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	cfg := appConfig(appBuildOf(), &logs)
	cfg.App.Legal = &language.LegalConfig{Origin: landing}
	s, err := frontend.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_ = body(t, do(t, s.Handler(), http.MethodGet, "/en/imprint?token=abc-4711-secret", nil))
	var seen []any
	for _, raw := range bytes.Split(bytes.TrimSpace(logs.Bytes()), []byte("\n")) {
		var entry map[string]any
		if json.Unmarshal(raw, &entry) == nil && entry["route"] != nil {
			seen = append(seen, entry["route"])
		}
	}
	if len(seen) != 1 || seen[0] != "GET /en/imprint" {
		t.Errorf("routes = %v, want GET /en/imprint", seen)
	}
	if strings.Contains(logs.String(), "abc-4711-secret") {
		t.Errorf("the log holds the query:\n%s", logs.String())
	}
	scrape := body(t, do(t, s.MetricsHandler(), http.MethodGet, "/metrics", nil))
	if !strings.Contains(scrape, `route="GET /en/imprint"`) || strings.Contains(scrape, "abc-4711-secret") {
		t.Errorf("the metrics do not count the redirect by its pattern:\n%s", scrape)
	}
}

// TestAppLandingRefusesWhatItCannotServe pins the start errors of an origin.
func TestAppLandingRefusesWhatItCannotServe(t *testing.T) {
	t.Parallel()
	for _, origin := range []string{
		"example.com", "ftp://example.com", "https://user:secret-4711@example.com", "https://example.com/path",
		"https://example.com?q=secret-4711", "https://example.com#secret-4711",
	} {
		cfg := appConfig(appBuildOf(), io.Discard)
		cfg.App.Legal = &language.LegalConfig{Origin: origin}
		_, err := frontend.New(cfg)
		if err == nil || !strings.Contains(err.Error(), "Config.App.Legal: language: invalid config") {
			t.Errorf("Origin %q: error = %v", origin, err)
			continue
		}
		if strings.Contains(err.Error(), "secret-4711") || strings.Contains(err.Error(), "example.com") {
			t.Errorf("Origin %q: the error quotes the value: %v", origin, err)
		}
	}
	// A locale form is a legal path with an origin, so a prefix of it is refused.
	cfg := appConfig(appBuildOf(), io.Discard)
	cfg.App.Legal = &language.LegalConfig{Origin: landing}
	cfg.App.ReservedPrefixes = []string{"/en/"}
	if _, err := frontend.New(cfg); err == nil || !strings.Contains(err.Error(), "Config.App.Legal serves /en/imprint") {
		t.Errorf("a reserved /en/ with an origin: %v", err)
	}
	// Without an origin the locale forms belong to the app.
	cfg.App.Legal = &language.LegalConfig{}
	if _, err := frontend.New(cfg); err != nil {
		t.Errorf("a reserved /en/ without an origin: %v", err)
	}
}
