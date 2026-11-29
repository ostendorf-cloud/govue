// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package frontend_test

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/govue/favicon"
	"github.com/ostendorf-cloud/govue/frontend"
	"github.com/ostendorf-cloud/govue/internal/configtext/configtexttest"
	"github.com/ostendorf-cloud/govue/themeboot"
)

const darkColor = "#0b1f1c"

func TestPagesCarryOneThemeColorPerMode(t *testing.T) {
	cfg := testConfig(buildOf(routes), io.Discard)
	cfg.ThemeColorDark = darkColor
	s, err := frontend.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/de/", "/en/imprint", "/de/missing"} {
		res := do(t, s.Handler(), http.MethodGet, target, nil)
		page := body(t, res)
		light := `<meta name="theme-color" content="` + themeColor + `" media="` + favicon.MediaLight + `">`
		dark := `<meta name="theme-color" content="` + darkColor + `" media="` + favicon.MediaDark + `">`
		if !strings.Contains(page, light) || !strings.Contains(page, dark) {
			t.Errorf("%s: no theme-color tag per mode: %s", target, page)
		}
		if strings.Count(page, `<meta name="theme-color"`) != 2 {
			t.Errorf("%s: want exactly two theme-color tags: %s", target, page)
		}
		// The tags come ahead of the script, which reads them while the
		// head is parsed.
		if strings.Index(page, dark) > strings.Index(page, "<script>") {
			t.Errorf("%s: the theme-color tags follow the boot script", target)
		}

		// The served script is the one the policy allows: the colours are
		// in the tags, not in the script, so the hash does not change.
		const open = "<script>"
		start := strings.Index(page, open)
		end := strings.Index(page, "</script>")
		sum := sha256.Sum256([]byte(page[start+len(open) : end]))
		source := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
		if source != themeboot.Hash() || !strings.Contains(res.Header.Get("Content-Security-Policy"), source) {
			t.Errorf("%s: the served script hashes to %s, the policy is %s", target, source,
				res.Header.Get("Content-Security-Policy"))
		}
	}
}

func TestOneThemeColorWithoutADarkColor(t *testing.T) {
	page := body(t, do(t, newServer(t).Handler(), http.MethodGet, "/de/", nil))
	if !strings.Contains(page, `<meta name="theme-color" content="`+themeColor+`">`) ||
		strings.Count(page, `<meta name="theme-color"`) != 1 || strings.Contains(page, `media="`+favicon.MediaDark) {
		t.Errorf("want one theme-color tag without a media query: %s", page)
	}
}

const (
	routeLight = "#112233"
	routeDark  = "#445566"
)

func lightTag(color string) string {
	return `<meta name="theme-color" content="` + color + `" media="` + favicon.MediaLight + `">`
}

func darkTag(color string) string {
	return `<meta name="theme-color" content="` + color + `" media="` + favicon.MediaDark + `">`
}

// TestPagesCarryTheThemeColorPairOfTheirRoute covers a route with a pair, a
// route without one and the dark value, with and without a dark colour of the
// site. The 404 pages and the other language of the route keep the site pair.
func TestPagesCarryTheThemeColorPairOfTheirRoute(t *testing.T) {
	tests := []struct {
		name     string
		siteDark string
		// pairs maps a target to the colours its page must carry, light then dark.
		pairs map[string][2]string
	}{
		{
			name:     "site with a pair",
			siteDark: darkColor,
			pairs: map[string][2]string{
				"/de/imprint":   {routeLight, routeDark},
				"/de/":          {routeLight, routeDark},
				"/en/imprint":   {themeColor, darkColor},
				"/de/privacy":   {themeColor, darkColor},
				"/de/%C3%BCber": {routeLight, routeDark},
				"/de/missing":   {themeColor, darkColor},
			},
		},
		{
			name: "site with one colour",
			pairs: map[string][2]string{
				"/de/imprint": {routeLight, routeDark},
				"/en/imprint": {themeColor, ""},
				"/de/missing": {themeColor, ""},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig(buildOf(routes), io.Discard)
			cfg.ThemeColorDark = tt.siteDark
			cfg.ThemeColorRoutes = map[string]favicon.ThemeColors{
				"/de/imprint": {Light: routeLight, Dark: routeDark},
				"/de/":        {Light: routeLight, Dark: routeDark},
				"/de/über":    {Light: routeLight, Dark: routeDark},
			}
			s, err := frontend.New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			for target, want := range tt.pairs {
				page := body(t, do(t, s.Handler(), http.MethodGet, target, nil))
				if want[1] == "" {
					if !strings.Contains(page, `<meta name="theme-color" content="`+want[0]+`">`) ||
						strings.Count(page, `<meta name="theme-color"`) != 1 {
						t.Errorf("%s: want the one site tag %s: %s", target, want[0], page)
					}
					continue
				}
				if !strings.Contains(page, lightTag(want[0])) || !strings.Contains(page, darkTag(want[1])) {
					t.Errorf("%s: want the pair %v: %s", target, want, page)
				}
				if strings.Count(page, `<meta name="theme-color"`) != 2 {
					t.Errorf("%s: want exactly two theme-color tags: %s", target, page)
				}
				// The pair of a route never leaks onto another page.
				other := routeLight
				if want[0] == routeLight {
					other = themeColor
				}
				if strings.Contains(page, `content="`+other+`"`) {
					t.Errorf("%s: the page carries the colour %s of another page: %s", target, other, page)
				}
				if strings.Index(page, darkTag(want[1])) > strings.Index(page, "<script>") {
					t.Errorf("%s: the theme-color tags follow the boot script", target)
				}
			}
		})
	}
}

// TestThemeBootPathDoesNotReachThe404Page: a WithPath a site puts into
// ThemeBoot is no page of its own, so the 404 pages keep the site pair.
func TestThemeBootPathDoesNotReachThe404Page(t *testing.T) {
	cfg := testConfig(buildOf(routes), io.Discard)
	cfg.ThemeColorDark = darkColor
	cfg.ThemeColorRoutes = map[string]favicon.ThemeColors{"/de/imprint": {Light: routeLight, Dark: routeDark}}
	cfg.ThemeBoot = append(cfg.ThemeBoot, themeboot.WithPath("/de/imprint"))
	s, err := frontend.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	missing := body(t, do(t, s.Handler(), http.MethodGet, "/de/missing", nil))
	if !strings.Contains(missing, lightTag(themeColor)) || strings.Contains(missing, routeLight) {
		t.Errorf("the 404 page does not carry the site pair: %s", missing)
	}
	imprint := body(t, do(t, s.Handler(), http.MethodGet, "/de/imprint", nil))
	if !strings.Contains(imprint, lightTag(routeLight)) {
		t.Errorf("the page lost its own pair: %s", imprint)
	}
	privacy := body(t, do(t, s.Handler(), http.MethodGet, "/de/privacy", nil))
	if !strings.Contains(privacy, lightTag(themeColor)) || strings.Contains(privacy, routeLight) {
		t.Errorf("a page without an entry does not carry the site pair: %s", privacy)
	}
}

// TestRoutePairsLeaveTheHashAndTheIconFilesAlone: the colours live in the
// tags, so one hash covers every page, and the favicon files are the same
// bytes for every route.
func TestRoutePairsLeaveTheHashAndTheIconFilesAlone(t *testing.T) {
	cfg := testConfig(buildOf(routes), io.Discard)
	cfg.ThemeColorDark = darkColor
	cfg.ThemeColorRoutes = map[string]favicon.ThemeColors{"/de/imprint": {Light: routeLight, Dark: routeDark}}
	s, err := frontend.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	res := do(t, s.Handler(), http.MethodGet, "/de/imprint", nil)
	page := body(t, res)
	const open = "<script>"
	start := strings.Index(page, open)
	end := strings.Index(page, "</script>")
	sum := sha256.Sum256([]byte(page[start+len(open) : end]))
	source := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	if source != themeboot.Hash() || !strings.Contains(res.Header.Get("Content-Security-Policy"), source) {
		t.Errorf("the served script hashes to %s, the policy is %s", source, res.Header.Get("Content-Security-Policy"))
	}
	if err := favicon.CheckPage([]byte(page), buildOf(routes)); err != nil {
		t.Errorf("the page fails the favicon check: %v", err)
	}
	for _, name := range []string{favicon.SVGFile, favicon.PNGFile, favicon.TouchFile} {
		if res := do(t, s.Handler(), http.MethodGet, "/"+name, nil); res.StatusCode != http.StatusOK {
			t.Errorf("/%s status = %d, want 200", name, res.StatusCode)
		}
	}
}

func TestNewRefusesAPageWithItsOwnThemeColorEvenWithRoutes(t *testing.T) {
	build := buildOf(routes)
	build["de/imprint/index.html"] = &fstest.MapFile{Data: []byte(
		`<!doctype html><html lang="de"><head><meta name="theme-color" content="#abcdef"></head><body></body></html>`)}
	cfg := testConfig(build, io.Discard)
	cfg.ThemeColorRoutes = map[string]favicon.ThemeColors{"/de/imprint": {Light: routeLight, Dark: routeDark}}
	_, err := frontend.New(cfg)
	if err == nil || !strings.Contains(err.Error(), "page de/imprint/index.html: the page already carries icon links or a theme-color tag") {
		t.Errorf("error = %v, want the refusal of the page", err)
	}
}

func TestNewRefusesBadThemeColorRoutesWithoutQuotingThem(t *testing.T) {
	const marker = "bad-colour-marker"
	tests := []struct {
		name   string
		routes map[string]favicon.ThemeColors
		colour bool
		want   string
	}{
		{
			name:   "light colour",
			routes: map[string]favicon.ThemeColors{"/de/imprint": {Light: marker, Dark: routeDark}},
			colour: true, want: "Config.ThemeColorRoutes",
		},
		{
			name:   "dark colour",
			routes: map[string]favicon.ThemeColors{"/de/imprint": {Light: routeLight, Dark: "#" + marker}},
			colour: true, want: "Config.ThemeColorRoutes",
		},
		{
			name:   "missing dark colour",
			routes: map[string]favicon.ThemeColors{"/de/imprint": {Light: routeLight}},
			colour: true, want: "Config.ThemeColorRoutes",
		},
		{
			name:   "key is no page",
			routes: map[string]favicon.ThemeColors{"/de/" + marker: {Light: routeLight, Dark: routeDark}},
			want:   "Config.ThemeColorRoutes: 1 of 1 keys are no page of sitemap.xml",
		},
		{
			name:   "key is a page of no language",
			routes: map[string]favicon.ThemeColors{"/imprint": {Light: routeLight, Dark: routeDark}},
			want:   "Config.ThemeColorRoutes: 1 of 1 keys are no page of sitemap.xml",
		},
		{
			name:   "key is a 404 page",
			routes: map[string]favicon.ThemeColors{"/de/404": {Light: routeLight, Dark: routeDark}},
			want:   "Config.ThemeColorRoutes: 1 of 1 keys are no page of sitemap.xml",
		},
		{
			name:   "key is the slash form of a page",
			routes: map[string]favicon.ThemeColors{"/de/imprint/": {Light: routeLight, Dark: routeDark}},
			want:   "Config.ThemeColorRoutes: 1 of 1 keys are no page of sitemap.xml",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig(buildOf(routes), io.Discard)
			cfg.ThemeColorRoutes = tt.routes
			_, err := frontend.New(cfg)
			configtexttest.AssertHidden(t, err, marker, tt.want)
			if tt.colour && !errors.Is(err, favicon.ErrThemeColor) {
				t.Errorf("error = %v, want ErrThemeColor", err)
			}
		})
	}
}

func TestNewRefusesABadDarkThemeColorWithoutQuotingIt(t *testing.T) {
	for _, bad := range []string{"hunter2", "#hunter2", "#0f766e\"><script>hunter2", "red"} {
		cfg := testConfig(buildOf(routes), io.Discard)
		cfg.ThemeColorDark = bad
		_, err := frontend.New(cfg)
		configtexttest.AssertHidden(t, err, bad, "Config.ThemeColorDark")
	}
}
