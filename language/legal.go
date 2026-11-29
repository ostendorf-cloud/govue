// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package language

import (
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// legalDefault is the language the German aliases redirect to.
const legalDefault = "de"

// legalRoute is one path of the legal redirect set. lang is the fixed target
// language, or empty when the target follows the visitor.
type legalRoute struct {
	path  string
	page  string
	lang  string
	terms bool
}

// legalRoutes is the whole redirect set. The targets are built from this
// table and a configured code only.
var legalRoutes = []legalRoute{
	{path: "/imprint", page: "imprint"},
	{path: "/privacy", page: "privacy"},
	{path: "/terms", page: "terms", terms: true},
	{path: "/impressum", page: "imprint", lang: legalDefault},
	{path: "/datenschutz", page: "privacy", lang: legalDefault},
	{path: "/datenschutzerklaerung", page: "privacy", lang: legalDefault},
	{path: "/agb", page: "terms", lang: legalDefault, terms: true},
}

// LegalConfig configures HandleLegal. The zero value serves German and
// English with German as the default, CookieName as the cookie and no terms
// paths.
type LegalConfig struct {
	// Config holds the languages, the default and the cookie, with the
	// rules of Redirect. Languages must contain de, the target of the German
	// aliases.
	Config
	// Terms registers /terms and /agb as well. Only a site that sells
	// something has terms, so the zero value leaves them out and a site
	// without a terms page never redirects to a missing page.
	Terms bool
	// Origin is the origin of the site that serves the legal pages, such as
	// https://example.com, for a server that serves none itself. Empty keeps
	// the Location a path, /en/imprint. Set, every Location is absolute,
	// Origin + /<code>/<page>, and the locale forms /<code>/<page> redirect
	// there too, for each configured language. It takes the rules of
	// envconf.Loader.URL: http or https, a host, no credentials, query or
	// fragment, and no path. A trailing slash is dropped, and an error never
	// quotes the value. The host must be ASCII, so an IDN is given as
	// punycode. The Location is built from Origin, this table and a configured
	// code only, never from the request.
	Origin string
}

// HandleLegal registers the redirects of the legal pages on mux: /imprint and
// /privacy to the page in the visitor's language, and the German aliases
// /impressum, /datenschutz and /datenschutzerklaerung to the German page. With
// Terms set, /terms and /agb follow the same rules. A canonical page is /<code>/<page>, such as /en/imprint, the
// path the route table of the Vue package gives.
//
// Each path is registered as an exact pattern and with one trailing slash,
// each once as "GET path", which also matches HEAD, and once without a
// method, which answers 405 with an Allow header. The paths are case
// sensitive. Every answer is a 302 with Cache-Control: no-store and no body.
// A redirect that follows the visitor also carries Vary: Accept-Language,
// Cookie. The Location is built from a fixed table and a configured code
// only: the request path, the query, the Host header, the cookie value and
// the header text never reach it.
//
// With Origin set the Location is absolute and the locale forms, such as
// /en/imprint, are registered as redirects to the same page on that origin.
// A server whose pages live on a landing site uses it, and wrap puts the
// redirects behind its own chain.
//
// wrap is applied to each handler, nil for none. The redirects need no
// session and no CSRF check, so a site mounts them outside that chain.
//
// The pattern without a method keeps the 405 behind a method-less catch-all
// such as mux.Handle("/", notFound). It conflicts with a catch-all bound to a
// method, such as "GET /", "GET /{path...}" or "GET /{page}": ServeMux then
// panics at registration. The message ends in one of these lines, depending
// on which pattern was registered first:
//
//	/imprint matches more methods than GET /, but has a more specific path pattern
//	GET / matches fewer methods than /imprint, but has a more general path pattern
//
// The fix is a catch-all without a method, mux.Handle("/", ...), which
// answers other methods itself.
//
// HandleLegal returns an error wrapping ErrConfig and registers nothing when
// cfg is invalid. It panics like ServeMux.Handle when a path is registered
// already or conflicts as above.
func HandleLegal(mux *http.ServeMux, cfg LegalConfig, wrap func(http.Handler) http.Handler) error {
	p, err := cfg.plan()
	if err != nil {
		return err
	}
	if wrap == nil {
		wrap = func(next http.Handler) http.Handler { return next }
	}
	for _, route := range p.routes {
		h := wrap(&legalRedirect{rd: p.rd, origin: p.origin, page: route.page, lang: route.lang})
		for _, path := range []string{route.path, route.path + "/{$}"} {
			mux.Handle("GET "+path, h)
			mux.Handle(path, h)
		}
	}
	return nil
}

// Paths returns the exact path of every redirect HandleLegal registers for
// cfg, such as /imprint and /agb, without the trailing slash form. With Origin
// set it lists the locale forms as well, such as /en/imprint. A site uses it
// to keep another route off these paths. It returns an error wrapping
// ErrConfig when cfg is invalid, the same error HandleLegal returns.
func (c LegalConfig) Paths() ([]string, error) {
	p, err := c.plan()
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(p.routes))
	for i, route := range p.routes {
		paths[i] = route.path
	}
	return paths, nil
}

// legalPlan is a validated LegalConfig: the language choice, the normalized
// origin and the redirects to register, in registration order.
type legalPlan struct {
	rd     *redirector
	origin string
	routes []legalRoute
}

// plan validates c and returns what HandleLegal registers.
func (c LegalConfig) plan() (*legalPlan, error) {
	rd, err := newRedirector(c.Config)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(rd.languages, legalDefault) {
		return nil, fmt.Errorf("%w: the legal pages need the language %q for the German aliases", ErrConfig, legalDefault)
	}
	origin, err := legalOrigin(c.Origin)
	if err != nil {
		return nil, err
	}
	p := &legalPlan{rd: rd, origin: origin}
	for _, route := range legalRoutes {
		if route.terms && !c.Terms {
			continue
		}
		p.routes = append(p.routes, route)
	}
	if origin == "" {
		return p, nil
	}
	// The pages live on the landing origin, so the locale forms redirect
	// there too. Without an origin the site's own router serves them.
	for _, page := range legalPages {
		if page == "terms" && !c.Terms {
			continue
		}
		for _, code := range rd.languages {
			p.routes = append(p.routes, legalRoute{path: "/" + code + "/" + page, page: page, lang: code})
		}
	}
	return p, nil
}

// legalPages lists the pages of the set, in the order of legalRoutes.
var legalPages = []string{"imprint", "privacy", "terms"}

// legalOrigin returns raw as scheme://host[:port] in lower case with no
// trailing slash, or "" for an empty raw. It applies the rules of
// envconf.Loader.URL, and a path is refused as well, since the target is built
// as origin + /<code>/<page>. A port outside 1 to 65535 is refused. The same
// inputs are accepted and refused by legalOrigin in web/src/i18n/legal.ts, and
// both test tables list the same rows. No error carries the value.
func legalOrigin(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return "", fmt.Errorf("%w: Origin must be a valid URL (the value is not shown)", ErrConfig)
	case u.Scheme != "http" && u.Scheme != "https":
		return "", fmt.Errorf("%w: Origin must start with http:// or https:// (the value is not shown)", ErrConfig)
	case u.Host == "" || u.Hostname() == "":
		return "", fmt.Errorf("%w: Origin must contain a host (the value is not shown)", ErrConfig)
	case u.User != nil:
		return "", fmt.Errorf("%w: Origin must not contain credentials", ErrConfig)
	case u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || strings.Contains(raw, "#"):
		return "", fmt.Errorf("%w: Origin must not contain a query or a fragment (the value is not shown)", ErrConfig)
	case strings.TrimSuffix(u.EscapedPath(), "/") != "" || u.Opaque != "":
		return "", fmt.Errorf("%w: Origin must not contain a path (the value is not shown)", ErrConfig)
	case !plainHost(u.Host):
		return "", fmt.Errorf("%w: Origin must hold an ASCII host and a numeric port (the value is not shown)", ErrConfig)
	case !validPort(u.Port()):
		return "", fmt.Errorf("%w: Origin port must be between 1 and 65535 (the value is not shown)", ErrConfig)
	case !validHostname(u.Hostname(), strings.HasPrefix(u.Host, "[")):
		return "", fmt.Errorf("%w: Origin must hold a valid host name or IP address (the value is not shown)", ErrConfig)
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// validPort reports whether port is empty or a number from 1 to 65535. The
// parser has already refused anything but digits.
func validPort(port string) bool {
	if port == "" {
		return true
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}

// validHostname applies the host rules that the URL parser of a browser
// applies, so the Go side and legalOrigin in web/src/i18n/legal.ts accept the
// same values. A bracketed host must be an IPv6 address. Any other host holds
// none of the characters < > ^ | [ ], and when its last label is a number,
// such as 256.1.1.1 or 0x7f.1, it must be a dotted quad with decimal parts
// from 0 to 255 and no leading zero, a form that every parser reads the same
// way.
func validHostname(name string, bracketed bool) bool {
	if bracketed {
		addr, err := netip.ParseAddr(name)
		return err == nil && addr.Is6()
	}
	label := strings.TrimSuffix(name, ".")
	label = label[strings.LastIndex(label, ".")+1:]
	if isNumberLabel(label) {
		addr, err := netip.ParseAddr(name)
		return err == nil && addr.Is4()
	}
	return !strings.ContainsAny(name, "<>^|[]")
}

// isNumberLabel reports whether label is all decimal digits or a 0x prefix
// with hexadecimal digits, the labels that a browser reads as an IPv4 number.
func isNumberLabel(label string) bool {
	if label == "" {
		return false
	}
	digits := label
	isDigit := func(c rune) bool { return '0' <= c && c <= '9' }
	if len(label) >= 2 && label[0] == '0' && (label[1] == 'x' || label[1] == 'X') {
		digits = label[2:]
		isDigit = func(c rune) bool { return '0' <= c && c <= '9' || 'a' <= c|0x20 && c|0x20 <= 'f' }
	}
	return strings.IndexFunc(digits, func(c rune) bool { return !isDigit(c) }) < 0
}

// plainHost reports whether host is printable ASCII with no escape, no
// backslash and no empty port, so the Location carries what was configured.
func plainHost(host string) bool {
	if strings.HasSuffix(host, ":") {
		return false
	}
	for i := 0; i < len(host); i++ {
		if c := host[i]; c <= 0x20 || c >= 0x7f || c == '\\' || c == '%' || c == '@' {
			return false
		}
	}
	return true
}

// legalRedirect answers one path of the set.
type legalRedirect struct {
	rd *redirector
	// origin is the landing origin, or empty for a Location with a path only.
	origin string
	page   string
	// lang is the fixed target language, empty to follow the visitor.
	lang string
}

func (l *legalRedirect) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	h := w.Header()
	lang := l.lang
	if lang == "" {
		lang = l.rd.pick(r)
		h.Add("Vary", "Accept-Language, Cookie")
	}
	h.Set("Cache-Control", "no-store")
	h.Set("Location", l.origin+"/"+lang+"/"+l.page)
	w.WriteHeader(http.StatusFound)
}
