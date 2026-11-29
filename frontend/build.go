// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package frontend

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/ostendorf-cloud/govue/favicon"
	"github.com/ostendorf-cloud/govue/themeboot"
)

// The fixed names of the build.
const (
	sitemapFile = "sitemap.xml"
	robotsFile  = "robots.txt"
	assetsDir   = "assets"
	// notFoundFile is the 404 page of one language, <code>/404.html.
	notFoundFile = "404.html"
)

// The legal pages a build must and may have, the paths of the Vue package's
// legalRouteDefs.
var (
	requiredLegal = []string{"imprint", "privacy"}
	optionalLegal = "terms"
)

// maxSitemapBytes is the 50 MiB limit of the sitemap protocol.
const maxSitemapBytes = 50 << 20

// sitemapNamespace is the namespace of a sitemap's urlset element.
const sitemapNamespace = "http://www.sitemaps.org/schemas/sitemap/0.9"

// The Cache-Control values. A hashed name changes with its content, so it
// never goes stale. Everything else is revalidated with its ETag, except the
// favicon files, the sitemap and robots.txt, which keep the lifetimes the
// sites used before.
const (
	cacheImmutable = "public, max-age=31536000, immutable"
	cacheNoCache   = "no-cache"
	cacheDay       = "public, max-age=86400"
	cacheHour      = "public, max-age=3600"
)

// contentTypes is the closed table of the extensions served from assets/
// and the root. A file with another extension fails startup, so no file is
// ever served with a guessed type. HTML is not in it: a page is served only
// through the sitemap.
var contentTypes = map[string]string{
	".js":          "text/javascript; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".json":        "application/json",
	".webmanifest": "application/manifest+json",
	".txt":         "text/plain; charset=utf-8",
	".xml":         "application/xml; charset=utf-8",
	".svg":         "image/svg+xml",
	".png":         "image/png",
	".jpg":         "image/jpeg",
	".jpeg":        "image/jpeg",
	".gif":         "image/gif",
	".webp":        "image/webp",
	".avif":        "image/avif",
	".ico":         "image/x-icon",
	".woff2":       "font/woff2",
	".woff":        "font/woff",
	".ttf":         "font/ttf",
	".otf":         "font/otf",
	".wasm":        "application/wasm",
	".pdf":         "application/pdf",
	".mp4":         "video/mp4",
	".webm":        "video/webm",
	".mp3":         "audio/mpeg",
}

// sourceMapExt is the extension of a source map. A map holds the original
// sources, so it is not in contentTypes: loadAssets skips it unless
// Config.ServeSourceMaps is set, and then serves it as sourceMapType.
const (
	sourceMapExt  = ".map"
	sourceMapType = "application/json"
)

// fileSegment is one segment of a served file name: letters, digits, '.',
// '_' and '-', not starting with a dot. It is the shape Vite writes.
var fileSegment = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*$`)

// hashChars is the alphabet of a Vite content hash.
var hashChars = regexp.MustCompile(`^[A-Za-z0-9_-]{8}$`)

// file is one response body, read and hashed at startup.
type file struct {
	body         []byte
	contentType  string
	cacheControl string
	etag         string
}

func newFile(body []byte, contentType, cacheControl string) *file {
	sum := sha256.Sum256(body)
	return &file{
		body: body, contentType: contentType, cacheControl: cacheControl,
		etag: `"` + hex.EncodeToString(sum[:]) + `"`,
	}
}

// page is one loc of the sitemap.
type page struct {
	// pattern is the ServeMux pattern of the exact path.
	pattern string
	// slashPattern is the pattern of the other slash form, redirected to
	// location.
	slashPattern string
	// location is the canonical path as the sitemap writes it, escaped.
	location string
	// path is the decoded path.
	path string
	file *file
	// origin is the scheme and host of the loc.
	origin string
}

// site is the whole build, in memory.
type site struct {
	languages []string
	fallback  string
	pages     []page
	notFound  map[string]*file
	// assets and public are keyed by the decoded URL path.
	assets  map[string]*file
	public  map[string]*file
	sitemap *file
	robots  *file
	terms   bool
}

// sitePublicFixed are the root files a prerendered site serves itself, which
// no PublicFiles entry may name.
var sitePublicFixed = []string{favicon.SVGFile, favicon.PNGFile, favicon.TouchFile, sitemapFile, robotsFile}

// sitePublicServed names sitePublicFixed in the error of a refused entry.
const sitePublicServed = "a favicon file, the sitemap or robots.txt"

// checkPublicFiles checks the names of Config.PublicFiles against fixed, the
// root files the server serves itself, which served names in the error. A
// refused name is never quoted, the error gives its position.
func checkPublicFiles(names, fixed []string, served string) ([]string, error) {
	var problems []error
	seen := map[string]int{}
	for i, name := range names {
		_, typed := contentTypes[strings.ToLower(path.Ext(name))]
		switch {
		case !fileSegment.MatchString(name) || !typed:
			problems = append(problems, fmt.Errorf("frontend: Config.PublicFiles entry %d must be a file name of "+
				"letters, digits, '.', '_' and '-', not starting with a dot, with a known extension that is not "+
				"HTML (the value is not shown)", i+1))
		case slices.Contains(fixed, name):
			problems = append(problems, fmt.Errorf("frontend: Config.PublicFiles entry %d names a file that is "+
				"served already, %s (the value is not shown)", i+1, served))
		case seen[name] > 0:
			problems = append(problems, fmt.Errorf("frontend: Config.PublicFiles entry %d repeats entry %d "+
				"(the value is not shown)", i+1, seen[name]))
		default:
			seen[name] = i + 1
		}
	}
	return names, errors.Join(problems...)
}

// loadSite reads the build. opts are the theme boot options with the
// favicon links. languages has the default first.
func loadSite(build fs.FS, languages []string, fallback string, opts []themeboot.Option, publicFiles []string,
	sourceMaps bool,
) (*site, error) {
	s := &site{
		languages: languages,
		fallback:  fallback,
		notFound:  map[string]*file{},
	}
	var problems []error
	fail := func(err error) {
		if err != nil {
			problems = append(problems, err)
		}
	}

	raw, origin, err := s.loadSitemap(build, opts)
	fail(err)
	if err == nil {
		s.sitemap = newFile(raw, "application/xml; charset=utf-8", cacheHour)
		s.robots = newFile([]byte("User-agent: *\nAllow: /\n\nSitemap: "+origin+"/"+sitemapFile+"\n"),
			"text/plain; charset=utf-8", cacheHour)
		fail(s.checkLegal())
	}
	for _, code := range languages {
		name := code + "/" + notFoundFile
		f, err := loadHTML(build, name, opts)
		if err != nil {
			fail(fmt.Errorf("frontend: the build has no usable 404 page %s: %w", name, err))
			continue
		}
		f.cacheControl = cacheNoCache
		s.notFound[code] = f
	}
	s.assets, err = loadAssets(build, sourceMaps)
	fail(err)
	s.public, err = loadPublic(build, faviconFiles, publicFiles)
	fail(err)

	if err := errors.Join(problems...); err != nil {
		return nil, err
	}
	return s, nil
}

// faviconFiles are the three files of the favicon set, at the root of the
// build.
var faviconFiles = []string{favicon.SVGFile, favicon.PNGFile, favicon.TouchFile}

// loadPublic reads the fixed files and the PublicFiles entries from the root
// of the build, keyed by their URL path. A fixed name is named in an error,
// a PublicFiles entry by its position only.
func loadPublic(build fs.FS, fixedFiles, publicFiles []string) (map[string]*file, error) {
	public := map[string]*file{}
	var problems []error
	for i, name := range append(append([]string(nil), fixedFiles...), publicFiles...) {
		body, err := readRegular(build, name)
		switch {
		case err != nil && i < len(fixedFiles):
			// A fixed name of the favicon package, not a configuration value.
			problems = append(problems, fmt.Errorf("frontend: public file %s: %w", name, err))
			continue
		case err != nil:
			// A PublicFiles entry is a configuration value: the error gives its
			// position and the kind only, and wraps no *fs.PathError.
			problems = append(problems, fmt.Errorf("frontend: Config.PublicFiles entry %d: %w (the value is not shown)",
				i-len(fixedFiles)+1, fileKind(err)))
			continue
		}
		public["/"+name] = newFile(body, contentTypes[strings.ToLower(path.Ext(name))], cacheDay)
	}
	return public, errors.Join(problems...)
}

// errNotRegular is the kind of a build file that is a symbolic link, a
// directory or anything else but a regular file.
var errNotRegular = errors.New("not a regular file")

// errNotReadable is the kind of any other failed read.
var errNotReadable = errors.New("not readable")

// fileKind reduces an error of readRegular to its kind, with no path in it,
// for a file whose name is a configuration value. fs.ErrNotExist and
// fs.ErrPermission stay matchable with errors.Is.
func fileKind(err error) error {
	for _, kind := range []error{fs.ErrNotExist, fs.ErrPermission, errNotRegular} {
		if errors.Is(err, kind) {
			return kind
		}
	}
	return errNotReadable
}

// readRegular reads name, a regular file of build. A symbolic link, a
// directory and anything else fail: the build tools write none of them. An
// error may name the file.
func readRegular(build fs.FS, name string) ([]byte, error) {
	info, err := fs.Lstat(build, name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errNotRegular
	}
	return fs.ReadFile(build, name)
}

// loadHTML reads one page and injects the theme boot script and the icon
// links. A page without a head element, or one that carries icon links of
// its own, fails: it would serve no script, or the icons twice.
func loadHTML(build fs.FS, name string, opts []themeboot.Option) (*file, error) {
	body, err := readRegular(build, name)
	if err != nil {
		return nil, err
	}
	if favicon.Present(body) {
		return nil, errors.New("the page already carries icon links or a theme-color tag")
	}
	injected := themeboot.InjectStatic(body, opts...)
	if len(injected) == len(body) {
		return nil, errors.New("the page has no head element for the theme boot script")
	}
	return newFile(injected, "text/html; charset=utf-8", cacheNoCache), nil
}

// loadSitemap reads the sitemap and every page it lists, and returns the
// raw sitemap and the origin of its locs.
func (s *site) loadSitemap(build fs.FS, opts []themeboot.Option) (raw []byte, origin string, err error) {
	// The same regular file check as every other file of the build: a
	// symbolic link named sitemap.xml is refused, not followed.
	info, err := fs.Lstat(build, sitemapFile)
	if err != nil {
		return nil, "", fmt.Errorf("frontend: the build has no %s: %w", sitemapFile, err)
	}
	if !info.Mode().IsRegular() {
		return nil, "", fmt.Errorf("frontend: the build has no %s: not a regular file", sitemapFile)
	}
	f, err := build.Open(sitemapFile)
	if err != nil {
		return nil, "", fmt.Errorf("frontend: the build has no %s: %w", sitemapFile, err)
	}
	defer func() { _ = f.Close() }()
	raw, err = io.ReadAll(io.LimitReader(f, maxSitemapBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("frontend: read %s: %w", sitemapFile, err)
	}
	if len(raw) > maxSitemapBytes {
		return nil, "", fmt.Errorf("frontend: %s is larger than %d bytes", sitemapFile, maxSitemapBytes)
	}

	var doc struct {
		XMLName xml.Name
		URLs    []struct {
			Locs []string `xml:"loc"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal(raw, &doc); err != nil {
		return nil, "", fmt.Errorf("frontend: parse %s: %w", sitemapFile, err)
	}
	if doc.XMLName != (xml.Name{Space: sitemapNamespace, Local: "urlset"}) {
		return nil, "", fmt.Errorf("frontend: %s must be a urlset in the sitemap namespace", sitemapFile)
	}
	if len(doc.URLs) == 0 {
		return nil, "", fmt.Errorf("frontend: %s lists no url", sitemapFile)
	}

	var problems []error
	seen := map[string]bool{}
	for _, u := range doc.URLs {
		if len(u.Locs) != 1 {
			problems = append(problems, fmt.Errorf("frontend: a url of %s has %d locs, want one", sitemapFile, len(u.Locs)))
			continue
		}
		loc := strings.TrimSpace(u.Locs[0])
		p, err := s.loadPage(build, loc, origin, opts)
		if err != nil {
			problems = append(problems, err)
			continue
		}
		origin = p.origin
		if seen[p.path] {
			problems = append(problems, fmt.Errorf("frontend: loc %q is listed twice", loc))
			continue
		}
		seen[p.path] = true
		s.pages = append(s.pages, p)
	}
	if err := errors.Join(problems...); err != nil {
		return nil, "", err
	}
	return raw, origin, nil
}

// loadPage turns one loc into its page. wantOrigin is the origin of the
// first loc, empty for the first.
func (s *site) loadPage(build fs.FS, loc, wantOrigin string, opts []themeboot.Option) (page, error) {
	bad := func(reason string) (page, error) {
		return page{}, fmt.Errorf("frontend: loc %q of %s %s", loc, sitemapFile, reason)
	}
	u, err := url.Parse(loc)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return bad("is not an absolute http or https URL")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.User != nil || u.Opaque != "" {
		return bad("has a query, a fragment or userinfo")
	}
	origin := u.Scheme + "://" + u.Host
	if wantOrigin != "" && origin != wantOrigin {
		return bad("has another origin than the first loc, " + wantOrigin)
	}
	// The escaped path of a page becomes the Location of its slash form
	// redirect. A decoded path that starts with // or /\ would be read as a
	// scheme relative URL there, so it is refused first, whatever encoding
	// it came in. The encoding check and the language check below refuse it
	// a second time: no language code is empty or holds a backslash.
	p := u.Path
	if len(p) > 1 && (p[1] == '/' || p[1] == '\\') {
		return bad("starts with a double slash or a backslash after the leading slash")
	}
	escaped := u.EscapedPath()
	// Decoding %2f or %5c would change the segments, and %2e and %25 would
	// give a dot or a percent the request check refuses.
	if !encodingAllowed(escaped) {
		return bad("has an encoded slash, backslash, dot, percent or NUL")
	}
	segments := strings.Split(strings.TrimPrefix(p, "/"), "/")
	if !strings.HasPrefix(p, "/") || !slices.Contains(s.languages, segments[0]) {
		return bad("is not under a configured language prefix")
	}
	isRoot := len(segments) == 2 && segments[1] == ""
	if isRoot {
		segments = segments[:1]
	}
	for _, seg := range segments {
		if !plainSegment(seg) {
			return bad("has a segment that is not a plain path segment")
		}
	}
	if len(segments) == 1 && !isRoot {
		return bad("is a language prefix without its trailing slash")
	}

	name := strings.Join(segments, "/") + "/index.html"
	// The page gets the theme colour pair of its own path, if it has one.
	pageOpts := append(slices.Clone(opts), themeboot.WithPath(p))
	f, err := loadHTML(build, name, pageOpts)
	if err != nil {
		return page{}, fmt.Errorf("frontend: loc %q: page %s: %w", loc, name, err)
	}
	pg := page{path: p, location: escaped, file: f, origin: origin}
	if isRoot {
		pg.pattern = "GET /" + segments[0] + "/{$}"
		pg.slashPattern = "GET /" + segments[0]
	} else {
		pg.pattern = "GET " + p
		pg.slashPattern = "GET " + p + "/{$}"
	}
	return pg, nil
}

// plainSegment reports whether seg is a path segment the mux reads as
// itself: not empty, not starting with a dot, and free of backslash,
// percent, wildcard braces, white space and control characters.
func plainSegment(seg string) bool {
	if seg == "" || seg[0] == '.' || strings.ContainsAny(seg, "\\{}%") {
		return false
	}
	return strings.IndexFunc(seg, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r) || r == unicode.ReplacementChar
	}) < 0
}

// checkThemeColorRoutes requires every key of Config.ThemeColorRoutes to be
// the path of a page of the sitemap, so a typo or a route of another language
// fails startup instead of leaving a page on the site pair. A refused key is
// never quoted, the error gives the count.
func (s *site) checkThemeColorRoutes(routes map[string]favicon.ThemeColors) error {
	known := make(map[string]bool, len(s.pages))
	for _, p := range s.pages {
		known[p.path] = true
	}
	unknown := 0
	for route := range routes {
		if !known[route] {
			unknown++
		}
	}
	if unknown > 0 {
		return fmt.Errorf("frontend: Config.ThemeColorRoutes: %d of %d keys are no page of %s (the values are not shown)",
			unknown, len(routes), sitemapFile)
	}
	return nil
}

// checkLegal requires the imprint and the privacy page in every language
// and the terms page in every language or in none.
func (s *site) checkLegal() error {
	has := map[string]bool{}
	for _, p := range s.pages {
		has[p.path] = true
	}
	var problems []error
	for _, code := range s.languages {
		for _, name := range requiredLegal {
			if !has["/"+code+"/"+name] {
				problems = append(problems, fmt.Errorf("frontend: the build has no legal page /%s/%s in %s", code, name, sitemapFile))
			}
		}
	}
	terms := 0
	for _, code := range s.languages {
		if has["/"+code+"/"+optionalLegal] {
			terms++
		}
	}
	switch terms {
	case 0:
	case len(s.languages):
		s.terms = true
	default:
		problems = append(problems, fmt.Errorf("frontend: the build has the terms page in %d of %d languages, "+
			"want every language or none", terms, len(s.languages)))
	}
	return errors.Join(problems...)
}

// loadAssets reads every file under assets/, keyed by its URL path. A
// directory or file whose name starts with a dot is skipped and never
// served, and so is a source map unless sourceMaps is set. A name of another
// shape, a symbolic link, anything but a regular file and an extension
// outside contentTypes fail. A build without assets/ serves none.
func loadAssets(build fs.FS, sourceMaps bool) (map[string]*file, error) {
	assets := map[string]*file{}
	info, err := fs.Lstat(build, assetsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return assets, nil
	}
	if err != nil || !info.IsDir() {
		return assets, fmt.Errorf("frontend: %s of the build is not a directory", assetsDir)
	}
	var problems []error
	err = fs.WalkDir(build, assetsDir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == assetsDir {
			return nil
		}
		base := d.Name()
		if strings.HasPrefix(base, ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !fileSegment.MatchString(base) {
			problems = append(problems, fmt.Errorf("frontend: asset %s: the name is not letters, digits, '.', '_' and '-'", name))
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			problems = append(problems, fmt.Errorf("frontend: asset %s is not a regular file", name))
			return nil
		}
		ext := strings.ToLower(path.Ext(base))
		contentType, ok := contentTypes[ext]
		switch {
		case ext == sourceMapExt && !sourceMaps:
			// A source map publishes the original sources, such as the
			// hidden maps of Vite's build.sourcemap 'hidden'. Off unless the
			// site opts in.
			return nil
		case ext == sourceMapExt:
			contentType = sourceMapType
		case !ok:
			problems = append(problems, fmt.Errorf("frontend: asset %s has an extension that is not served", name))
			return nil
		}
		body, err := fs.ReadFile(build, name)
		if err != nil {
			return err
		}
		cache := cacheNoCache
		if hashedName(base) {
			cache = cacheImmutable
		}
		assets["/"+name] = newFile(body, contentType, cache)
		return nil
	})
	if err != nil {
		problems = append(problems, fmt.Errorf("frontend: read %s: %w", assetsDir, err))
	}
	return assets, errors.Join(problems...)
}

// hashedName reports whether base carries a Vite content hash: the name
// without its extension ends in '-' or '.' and eight hash characters, at
// least one of them a digit or a capital letter, as in index-BXa3k2_9.js.
// A name that fails is revalidated instead of cached for good, which costs a
// request and never serves a stale file.
func hashedName(base string) bool {
	stem := strings.TrimSuffix(base, path.Ext(base))
	if len(stem) < 10 {
		return false
	}
	hash := stem[len(stem)-8:]
	if sep := stem[len(stem)-9]; sep != '-' && sep != '.' {
		return false
	}
	return hashChars.MatchString(hash) && strings.ContainsFunc(hash, func(r rune) bool {
		return unicode.IsDigit(r) || unicode.IsUpper(r)
	})
}

// encodingAllowed reports whether an escaped path is free of the encodings
// whose decoded form would change the segments or give a dot, a percent, a
// backslash or a NUL: %2f, %5c, %2e, %25 and %00, in either case.
func encodingAllowed(escaped string) bool {
	lower := strings.ToLower(escaped)
	for _, enc := range []string{"%2f", "%5c", "%2e", "%25", "%00"} {
		if strings.Contains(lower, enc) {
			return false
		}
	}
	return true
}
