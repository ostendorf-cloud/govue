// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package language_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/govue/language"
)

// legalMux builds a mux like a site's: the legal redirects plus a catch-all
// that answers 404, so a path the set does not own is visible as such.
func legalMux(t *testing.T, cfg language.LegalConfig) *http.ServeMux {
	t.Helper()
	mux := http.NewServeMux()
	if err := language.HandleLegal(mux, cfg, nil); err != nil {
		t.Fatalf("HandleLegal: %v", err)
	}
	mux.Handle("/", http.NotFoundHandler())
	return mux
}

func TestHandleLegal_table(t *testing.T) {
	t.Parallel()
	mux := legalMux(t, language.LegalConfig{Terms: true})

	// The whole table, without cookie and header, so the visitor dependent
	// paths go to the default.
	tests := []struct {
		path   string
		want   string
		varies bool
	}{
		{"/imprint", "/de/imprint", true},
		{"/privacy", "/de/privacy", true},
		{"/terms", "/de/terms", true},
		{"/impressum", "/de/imprint", false},
		{"/datenschutz", "/de/privacy", false},
		{"/datenschutzerklaerung", "/de/privacy", false},
		{"/agb", "/de/terms", false},
	}
	for _, tt := range tests {
		for _, path := range []string{tt.path, tt.path + "/"} {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				t.Run(method+" "+path, func(t *testing.T) {
					t.Parallel()
					rec := serve(mux, method, path, nil)
					if rec.Code != http.StatusFound {
						t.Fatalf("status = %d, want 302", rec.Code)
					}
					if got := rec.Header().Get("Location"); got != tt.want {
						t.Fatalf("Location = %q, want %q", got, tt.want)
					}
					if got := rec.Header().Get("Cache-Control"); got != "no-store" {
						t.Fatalf("Cache-Control = %q", got)
					}
					vary := strings.Join(rec.Header().Values("Vary"), ",")
					if tt.varies && vary != "Accept-Language, Cookie" {
						t.Fatalf("Vary = %q, want Accept-Language, Cookie", vary)
					}
					if !tt.varies && vary != "" {
						t.Fatalf("Vary = %q on a fixed redirect", vary)
					}
					if rec.Body.Len() != 0 {
						t.Fatalf("body = %q, want none", rec.Body.String())
					}
				})
			}
		}
	}
}

func TestHandleLegal_germanAliasesIgnoreTheVisitor(t *testing.T) {
	t.Parallel()
	mux := legalMux(t, language.LegalConfig{Terms: true})
	hdr := map[string]string{"Cookie": "govue-language=en", "Accept-Language": "en"}
	for path, want := range map[string]string{
		"/impressum":             "/de/imprint",
		"/datenschutz":           "/de/privacy",
		"/datenschutzerklaerung": "/de/privacy",
		"/agb":                   "/de/terms",
	} {
		if got := serve(mux, http.MethodGet, path, hdr).Header().Get("Location"); got != want {
			t.Errorf("%s: Location = %q, want %q", path, got, want)
		}
	}
}

func TestHandleLegal_localeOrder(t *testing.T) {
	t.Parallel()
	mux := legalMux(t, language.LegalConfig{})

	tests := []struct {
		name   string
		cookie string
		accept string
		want   string
	}{
		{"cookie beats header", "govue-language=en", "de", "/en/privacy"},
		{"cookie de beats header en", "govue-language=de", "en", "/de/privacy"},
		{"header without cookie", "", "en-GB,de;q=0.5", "/en/privacy"},
		{"unknown cookie falls to header", "govue-language=fr", "en", "/en/privacy"},
		{"cookie is case sensitive", "govue-language=EN", "", "/de/privacy"},
		{"path like cookie is ignored", "govue-language=//evil.example", "", "/de/privacy"},
		{"nothing gives the default", "", "", "/de/privacy"},
		{"unknown language gives the default", "", "fr,es;q=0.9", "/de/privacy"},
		{"q values decide", "", "de;q=0.3,en;q=0.8", "/en/privacy"},
		{"q zero excludes", "", "de;q=0,en;q=0.1", "/en/privacy"},
		{"wildcard means the default", "", "*", "/de/privacy"},
		{"wildcard with the default excluded", "", "de;q=0,*", "/en/privacy"},
		{"bad q dropped, rest counts", "", "de;q=abc,en;q=0.5", "/en/privacy"},
		{"junk header", "", ";;,,=;q", "/de/privacy"},
		{"header path text", "", "//evil.example,en", "/en/privacy"},
		{"oversized header is absent", "", strings.Repeat("en,", 2000), "/de/privacy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hdr := map[string]string{}
			if tt.cookie != "" {
				hdr["Cookie"] = tt.cookie
			}
			if tt.accept != "" {
				hdr["Accept-Language"] = tt.accept
			}
			rec := serve(mux, http.MethodGet, "/privacy", hdr)
			if got := rec.Header().Get("Location"); got != tt.want {
				t.Fatalf("Location = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHandleLegal_defaultAndLanguages(t *testing.T) {
	t.Parallel()
	mux := legalMux(t, language.LegalConfig{Config: language.Config{Languages: []string{"de", "en"}, Default: "en"}})
	if got := serve(mux, http.MethodGet, "/imprint", nil).Header().Get("Location"); got != "/en/imprint" {
		t.Fatalf("default en: Location = %q", got)
	}
	if got := serve(mux, http.MethodGet, "/impressum", nil).Header().Get("Location"); got != "/de/imprint" {
		t.Fatalf("German alias with default en: Location = %q", got)
	}

	custom := legalMux(t, language.LegalConfig{Config: language.Config{Cookie: "lang"}, Terms: true})
	rec := serve(custom, http.MethodGet, "/terms", map[string]string{"Cookie": "lang=en; govue-language=de"})
	if got := rec.Header().Get("Location"); got != "/en/terms" {
		t.Fatalf("custom cookie: Location = %q", got)
	}
}

func TestHandleLegal_methods(t *testing.T) {
	t.Parallel()
	mux := legalMux(t, language.LegalConfig{Terms: true})
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions, "BREW"} {
		for _, path := range []string{"/imprint", "/impressum/", "/agb"} {
			rec := serve(mux, method, path, nil)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s: status = %d, want 405", method, path, rec.Code)
			}
			if got := rec.Header().Get("Allow"); got != "GET, HEAD" {
				t.Errorf("%s %s: Allow = %q", method, path, got)
			}
			if got := rec.Header().Get("Location"); got != "" {
				t.Errorf("%s %s: Location = %q", method, path, got)
			}
		}
	}
}

// TestHandleLegal_termsAreOptIn pins the zero value: no terms paths, so a
// site without a terms page never redirects to a missing page.
func TestHandleLegal_termsAreOptIn(t *testing.T) {
	t.Parallel()
	mux := legalMux(t, language.LegalConfig{})
	for _, path := range []string{"/terms", "/terms/", "/agb", "/agb/"} {
		rec := serve(mux, http.MethodGet, path, nil)
		if rec.Code != http.StatusNotFound || rec.Header().Get("Location") != "" {
			t.Errorf("%s: status = %d, Location = %q, want the catch-all 404", path, rec.Code, rec.Header().Get("Location"))
		}
	}
	for _, path := range []string{"/imprint", "/datenschutz"} {
		if rec := serve(mux, http.MethodGet, path, nil); rec.Code != http.StatusFound {
			t.Errorf("%s: status = %d, want 302", path, rec.Code)
		}
	}
}

// TestHandleLegal_notOwned pins the paths the set does not answer: other
// case, a second trailing slash, a sub path, a prefixed page.
func TestHandleLegal_notOwned(t *testing.T) {
	t.Parallel()
	mux := legalMux(t, language.LegalConfig{})
	for _, path := range []string{
		"/Imprint", "/IMPRESSUM", "/Datenschutz", "/imprint/x", "/impressum/de",
		"/imprints", "/de/imprint", "/en/privacy", "/datenschutzerklärung",
	} {
		rec := serve(mux, http.MethodGet, path, nil)
		if rec.Code != http.StatusNotFound || rec.Header().Get("Location") != "" {
			t.Errorf("%s: status = %d, Location = %q, want 404 without Location", path, rec.Code, rec.Header().Get("Location"))
		}
	}
}

// TestHandleLegal_noInputInLocation sends hostile requests through the mux
// and checks that no answer points off the site and that our redirects carry
// one of the fixed targets only.
func TestHandleLegal_noInputInLocation(t *testing.T) {
	t.Parallel()
	mux := legalMux(t, language.LegalConfig{})
	fixed := map[string]bool{}
	for _, lang := range []string{"de", "en"} {
		for _, page := range []string{"imprint", "privacy", "terms"} {
			fixed["/"+lang+"/"+page] = true
		}
	}
	targets := []string{
		"/imprint?next=//evil.example",
		"/imprint?%0d%0aSet-Cookie:x=y",
		"/impressum/?redirect=https://evil.example/",
		"/privacy?#frag",
		"//evil.example/imprint",
		"//evil.example",
		"/%2fevil.example/imprint",
		"/%5cevil.example",
		"/imprint/%2e%2e/%2e%2e/evil",
		"/./imprint",
		"/x/../imprint",
		"/imprint%2f",
		"/imprint%00",
	}
	for _, target := range targets {
		for _, host := range []string{"", "evil.example"} {
			req := newReq(http.MethodGet, target)
			if host != "" {
				req.Host = host
			}
			req.Header.Set("Accept-Language", "en")
			req.Header.Set("Cookie", "govue-language=//evil.example")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			loc := rec.Header().Get("Location")
			if loc == "" {
				continue
			}
			if strings.HasPrefix(loc, "//") || strings.HasPrefix(loc, "/\\") || strings.Contains(loc, "://") ||
				strings.ContainsAny(loc, "\r\n?#") {
				t.Errorf("%s (host %q): Location %q leaves the site or carries input", target, host, loc)
			}
			if rec.Code == http.StatusFound && !fixed[loc] {
				t.Errorf("%s (host %q): 302 to %q, not a fixed target", target, host, loc)
			}
		}
	}
}

// TestHandleLegal_handlerIgnoresThePath calls the registered handlers with
// paths they would never get from the mux. The target stays the table's.
func TestHandleLegal_handlerIgnoresThePath(t *testing.T) {
	t.Parallel()
	mux := legalMux(t, language.LegalConfig{})
	for _, alias := range []struct{ path, want string }{
		{"/impressum", "/de/imprint"},
		{"/imprint", "/en/imprint"},
	} {
		h, pattern := mux.Handler(newReq(http.MethodGet, alias.path))
		if pattern == "/" {
			t.Fatalf("%s: no legal handler", alias.path)
		}
		for _, raw := range []string{"//evil.example/x", "/evil?q=1", "/de/../../etc/passwd"} {
			req := newReq(http.MethodGet, "/")
			req.URL.Path = raw
			req.URL.RawQuery = "next=https://evil.example"
			req.Host = "evil.example"
			req.Header.Set("Accept-Language", "en")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if got := rec.Header().Get("Location"); got != alias.want {
				t.Errorf("%s with path %q: Location = %q, want %q", alias.path, raw, got, alias.want)
			}
		}
	}
}

func TestHandleLegal_wrap(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	wrapped := 0
	err := language.HandleLegal(mux, language.LegalConfig{}, func(next http.Handler) http.Handler {
		wrapped++
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Wrapped", "yes")
			next.ServeHTTP(w, r)
		})
	})
	if err != nil {
		t.Fatalf("HandleLegal: %v", err)
	}
	// imprint, privacy, impressum, datenschutz, datenschutzerklaerung.
	if wrapped != 5 {
		t.Fatalf("wrap called %d times, want 5", wrapped)
	}
	if rec := serve(mux, http.MethodGet, "/datenschutz/", nil); rec.Header().Get("X-Wrapped") != "yes" {
		t.Fatal("handler is not wrapped")
	}
}

func TestHandleLegal_config(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		cfg  language.LegalConfig
	}{
		{"no German", language.LegalConfig{Config: language.Config{Languages: []string{"en", "fr"}, Default: "en"}}},
		{"bad code", language.LegalConfig{Config: language.Config{Languages: []string{"de", "../x"}}}},
		{"default not listed", language.LegalConfig{Config: language.Config{Default: "fr"}}},
		{"bad cookie", language.LegalConfig{Config: language.Config{Cookie: "a b"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mux := http.NewServeMux()
			err := language.HandleLegal(mux, tt.cfg, nil)
			if !errors.Is(err, language.ErrConfig) {
				t.Fatalf("err = %v, want ErrConfig", err)
			}
			if _, pattern := mux.Handler(newReq(http.MethodGet, "/imprint")); pattern != "" {
				t.Fatalf("registered %q despite the error", pattern)
			}
		})
	}
}

func TestHandleLegal_duplicatePanics(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.Handle("GET /imprint", http.NotFoundHandler())
	defer func() {
		if recover() == nil {
			t.Fatal("no panic for a path registered twice")
		}
	}()
	_ = language.HandleLegal(mux, language.LegalConfig{}, nil)
}

func TestHandleLegal_termsRegisterTwoMorePaths(t *testing.T) {
	t.Parallel()
	wrapped := 0
	err := language.HandleLegal(http.NewServeMux(), language.LegalConfig{Terms: true}, func(next http.Handler) http.Handler {
		wrapped++
		return next
	})
	if err != nil {
		t.Fatalf("HandleLegal: %v", err)
	}
	// The five of TestHandleLegal_wrap plus terms and agb.
	if wrapped != 7 {
		t.Fatalf("wrap called %d times, want 7", wrapped)
	}
}

// TestHandleLegal_methodBoundCatchAllPanics documents a limit. HandleLegal
// registers each path without a method too, which conflicts with a catch-all
// bound to a method. ServeMux panics with the message below. The fix is a
// catch-all without a method, which the second half shows working.
func TestHandleLegal_methodBoundCatchAllPanics(t *testing.T) {
	t.Parallel()
	for _, catchAll := range []string{"GET /", "GET /{path...}", "GET /{page}"} {
		t.Run(catchAll, func(t *testing.T) {
			t.Parallel()
			mux := http.NewServeMux()
			mux.Handle(catchAll, http.NotFoundHandler())
			msg := func() (msg string) {
				defer func() { msg = fmt.Sprint(recover()) }()
				_ = language.HandleLegal(mux, language.LegalConfig{}, nil)
				return ""
			}()
			want := "/imprint matches more methods than " + catchAll + ", but has a more specific path pattern"
			if !strings.Contains(msg, want) {
				t.Fatalf("panic = %q, want it to contain %q", msg, want)
			}
		})
	}

	mux := http.NewServeMux()
	mux.Handle("/", http.NotFoundHandler())
	if err := language.HandleLegal(mux, language.LegalConfig{Terms: true}, nil); err != nil {
		t.Fatalf("HandleLegal behind a method-less catch-all: %v", err)
	}
}

// registeredPaths returns the candidates HandleLegal registered on a mux, found
// by asking the mux for each one.
func registeredPaths(t *testing.T, cfg language.LegalConfig, candidates []string) []string {
	t.Helper()
	mux := http.NewServeMux()
	if err := language.HandleLegal(mux, cfg, nil); err != nil {
		t.Fatalf("HandleLegal: %v", err)
	}
	var got []string
	for _, p := range candidates {
		if _, pattern := mux.Handler(newReq(http.MethodGet, p)); pattern != "" {
			got = append(got, p)
		}
	}
	return got
}

func TestLegalConfig_Paths(t *testing.T) {
	t.Parallel()
	candidates := []string{
		"/imprint", "/privacy", "/terms", "/impressum", "/datenschutz", "/datenschutzerklaerung", "/agb", "/other",
	}
	tests := []struct {
		name string
		cfg  language.LegalConfig
		want []string
	}{
		{"without terms", language.LegalConfig{}, []string{
			"/imprint", "/privacy", "/impressum", "/datenschutz", "/datenschutzerklaerung",
		}},
		{"with terms", language.LegalConfig{Terms: true}, []string{
			"/imprint", "/privacy", "/terms", "/impressum", "/datenschutz", "/datenschutzerklaerung", "/agb",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := tt.cfg.Paths()
			if err != nil {
				t.Fatalf("Paths: %v", err)
			}
			if strings.Join(got, " ") != strings.Join(tt.want, " ") {
				t.Fatalf("Paths = %v, want %v", got, tt.want)
			}
			// Paths names what HandleLegal registers and nothing else.
			if reg := registeredPaths(t, tt.cfg, candidates); strings.Join(reg, " ") != strings.Join(got, " ") {
				t.Fatalf("HandleLegal registered %v, Paths says %v", reg, got)
			}
		})
	}
}

func TestHandleLegal_originMakesTheLocationAbsolute(t *testing.T) {
	t.Parallel()
	cfg := language.LegalConfig{Terms: true, Origin: "https://example.com"}
	mux := legalMux(t, cfg)
	for _, tt := range []struct{ path, accept, want string }{
		{"/imprint", "", "https://example.com/de/imprint"},
		{"/imprint", "en", "https://example.com/en/imprint"},
		{"/privacy/", "en", "https://example.com/en/privacy"},
		{"/terms", "en", "https://example.com/en/terms"},
		{"/impressum", "en", "https://example.com/de/imprint"},
		{"/datenschutz", "en", "https://example.com/de/privacy"},
		{"/datenschutzerklaerung", "", "https://example.com/de/privacy"},
		{"/agb", "en", "https://example.com/de/terms"},
		{"/agb/", "", "https://example.com/de/terms"},
		// The locale forms follow neither the cookie nor the header.
		{"/en/imprint", "de", "https://example.com/en/imprint"},
		{"/de/imprint", "en", "https://example.com/de/imprint"},
		{"/en/privacy/", "", "https://example.com/en/privacy"},
		{"/de/terms", "en", "https://example.com/de/terms"},
		{"/en/terms/", "de", "https://example.com/en/terms"},
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			req := newReq(method, tt.path)
			if tt.accept != "" {
				req.Header.Set("Accept-Language", tt.accept)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != tt.want {
				t.Errorf("%s %s: %d to %q, want 302 to %q", method, tt.path, rec.Code, rec.Header().Get("Location"), tt.want)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("%s %s: Cache-Control = %q", method, tt.path, rec.Header().Get("Cache-Control"))
			}
		}
	}
}

func TestHandleLegal_originLocaleForms(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		cfg  language.LegalConfig
		want []string
	}{
		{"default languages, no terms", language.LegalConfig{Origin: "https://a.example"}, []string{
			"/imprint", "/privacy", "/impressum", "/datenschutz", "/datenschutzerklaerung",
			"/de/imprint", "/en/imprint", "/de/privacy", "/en/privacy",
		}},
		{"three languages and terms", language.LegalConfig{
			Config: language.Config{Languages: []string{"de", "en", "fr"}}, Terms: true, Origin: "https://a.example",
		}, []string{
			"/imprint", "/privacy", "/terms", "/impressum", "/datenschutz", "/datenschutzerklaerung", "/agb",
			"/de/imprint", "/en/imprint", "/fr/imprint", "/de/privacy", "/en/privacy", "/fr/privacy",
			"/de/terms", "/en/terms", "/fr/terms",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			paths, err := tt.cfg.Paths()
			if err != nil {
				t.Fatal(err)
			}
			if len(paths) != len(tt.want) {
				t.Errorf("Paths = %v, want %d entries %v", paths, len(tt.want), tt.want)
			}
			got := registeredPaths(t, tt.cfg, tt.want)
			if len(got) != len(tt.want) {
				t.Errorf("registered %v, want %v", got, tt.want)
			}
		})
	}
	// Without an origin the locale forms are not owned.
	if got := registeredPaths(t, language.LegalConfig{Terms: true}, []string{"/de/imprint", "/en/privacy", "/en/terms"}); len(got) != 0 {
		t.Errorf("locale forms without Origin: %v", got)
	}
}

func TestHandleLegal_originNeverTakesRequestInput(t *testing.T) {
	t.Parallel()
	mux := legalMux(t, language.LegalConfig{Terms: true, Origin: "https://example.com/"})
	for _, path := range []string{"/imprint", "/en/imprint", "/agb"} {
		req := newReq(http.MethodGet, path+"?next=https://evil.example/x&lang=//evil.example")
		req.Host = "evil.example"
		req.Header.Set("Accept-Language", "en, //evil.example;q=0.9")
		req.Header.Set("Cookie", "lang=https://evil.example")
		req.Header.Set("X-Forwarded-Host", "evil.example")
		req.Header.Set("Referer", "https://evil.example/")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		loc := rec.Header().Get("Location")
		if !strings.HasPrefix(loc, "https://example.com/") || strings.Contains(loc, "evil") || strings.Contains(loc, "?") {
			t.Errorf("%s: Location = %q", path, loc)
		}
	}
}

func TestHandleLegal_originMethods(t *testing.T) {
	t.Parallel()
	mux := legalMux(t, language.LegalConfig{Origin: "https://example.com"})
	for _, path := range []string{"/imprint", "/en/imprint", "/impressum/"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, newReq(http.MethodPost, path))
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" || rec.Header().Get("Location") != "" {
			t.Errorf("POST %s: %d, Allow %q, Location %q", path, rec.Code, rec.Header().Get("Allow"), rec.Header().Get("Location"))
		}
	}
}

func TestLegalConfig_Origin(t *testing.T) {
	t.Parallel()
	valid := map[string]string{
		"https://example.com":      "https://example.com",
		"https://example.com/":     "https://example.com",
		"http://localhost:5173":    "http://localhost:5173",
		"http://localhost:5173/":   "http://localhost:5173",
		"https://www.example.com":  "https://www.example.com",
		"https://xn--bcher-kva.de": "https://xn--bcher-kva.de",
		"http://[::1]:8080":        "http://[::1]:8080",
		// The same rows as the table of legalOrigin in web/src/i18n/legal.test.ts.
		"http://[::1]:8080/":           "http://[::1]:8080",
		"http://[::1]":                 "http://[::1]",
		"HTTPS://Example.COM/":         "https://example.com",
		"https://EXAMPLE.com:8443":     "https://example.com:8443",
		"https://example.com:443":      "https://example.com:443",
		"https://example.com:1":        "https://example.com:1",
		"https://example.com:65535":    "https://example.com:65535",
		"http://example.com:0080":      "http://example.com:0080",
		"https://192.168.0.1:8443":     "https://192.168.0.1:8443",
		"https://sub.example.com":      "https://sub.example.com",
		"https://example.com.":         "https://example.com.",
		"https://exa_mple.com":         "https://exa_mple.com",
		"https://xn--bcher-kva.de:444": "https://xn--bcher-kva.de:444",
		"https://1.2.3.4":              "https://1.2.3.4",
		"https://255.255.255.255:1":    "https://255.255.255.255:1",
		"http://[::ffff:1.2.3.4]":      "http://[::ffff:1.2.3.4]",
		"https://[2001:DB8::1]:8443":   "https://[2001:db8::1]:8443",
		"https://1example.com":         "https://1example.com",
		"https://a1.2b.com":            "https://a1.2b.com",
	}
	for raw, want := range valid {
		cfg := language.LegalConfig{Origin: raw}
		mux := legalMux(t, cfg)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, newReq(http.MethodGet, "/impressum"))
		if got := rec.Header().Get("Location"); got != want+"/de/imprint" {
			t.Errorf("Origin %q: Location = %q, want %q", raw, got, want+"/de/imprint")
		}
	}
	invalid := []string{
		"example.com", "//example.com", "/imprint", "ftp://example.com", "javascript:alert(1)", "https:example.com",
		"https://", "https:///x", "http://:80",
		"https://user@example.com", "https://user:secret-4711@example.com", "https://:secret-4711@example.com",
		"https://example.com?x=1", "https://example.com/?", "https://example.com#frag-4711", "https://example.com/#",
		"https://example.com/path", "https://example.com/path/", "https://example.com//", "https://example.com/%2f",
		"https://example.com:", "https://example.com:port", "https://example.com:99999x",
		"https://exämple.com", "https://example.com\\evil.example", "https://exa mple.com", "https://example.com%2eevil.example",
		"https://example.com\n", " https://example.com", "https://example.com\x00", "https://%65xample.com",
		"HTTPS://example.com\r\nX: y",
		// The same rows as the table of legalOrigin in web/src/i18n/legal.test.ts.
		"https:/example.com", "https:///example.com",
		"https://example.com/.", "https://example.com/..", "https://example.com/./", "https://example.com/../",
		"https://example.com:0", "https://example.com:00", "https://example.com:65536", "https://example.com:99999",
		"https://example.com:99999999999999999999", "https://example.com:-1", "https://example.com:+1",
		"https://:443", "https://@example.com", "https://example.com/x?y=1", "https://example.com/?x",
		"https://[::1", "https://[]", "https://[::1]x", "https://[::1]:", "https://exa<mple.com", "https://exa>mple.com",
		"https://exa^mple.com", "https://exa|mple.com", "https://exa]mple.com", "https://exa{mple.com",
		"https://exa}mple.com", "https://exa`mple.com", "https://example.com\t", "https://example\x00.com",
		"https://example.com\x7f", "https://example.com\xe2\x80\x8b", "https://256.1.1.1", "https://1.2.3.4.5", "https://0x7f.1",
		"https://01.2.3.4", "https://1.2.3.4.", "https://1.2.3", "https://12345", "https://0x", "https://example.0x1f",
		"https://[1.2.3.4]", "https://[zzzz]", "https://[1:2:3]", "https://[v1.x]", "https://[::1%25eth0]",
		"https://[::1]:99999", "https://1.2.3.4:0", "https://example.com:80:80",
	}
	for _, raw := range invalid {
		cfg := language.LegalConfig{Origin: raw}
		mux := http.NewServeMux()
		err := language.HandleLegal(mux, cfg, nil)
		if !errors.Is(err, language.ErrConfig) {
			t.Errorf("Origin %q: HandleLegal error = %v, want ErrConfig", raw, err)
			continue
		}
		if _, perr := cfg.Paths(); !errors.Is(perr, language.ErrConfig) {
			t.Errorf("Origin %q: Paths error = %v, want ErrConfig", raw, perr)
		}
		for _, secret := range []string{"secret-4711", "example.com", "evil", "frag-4711", "alert"} {
			if strings.Contains(raw, secret) && strings.Contains(err.Error(), secret) {
				t.Errorf("Origin %q: the error quotes %q: %v", raw, secret, err)
			}
		}
		if _, pattern := mux.Handler(newReq(http.MethodGet, "/imprint")); pattern != "" {
			t.Errorf("Origin %q: an invalid config registered %q", raw, pattern)
		}
	}
}

func TestLegalConfig_PathsRefusesAnInvalidConfig(t *testing.T) {
	t.Parallel()
	for name, cfg := range map[string]language.LegalConfig{
		"no German": {Config: language.Config{Languages: []string{"en"}, Default: "en"}},
		"bad code":  {Config: language.Config{Languages: []string{"de", "../x"}}},
	} {
		if paths, err := cfg.Paths(); !errors.Is(err, language.ErrConfig) || paths != nil {
			t.Errorf("%s: Paths = %v, %v, want nil and ErrConfig", name, paths, err)
		}
	}
}
