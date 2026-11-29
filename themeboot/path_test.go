// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package themeboot_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/govue/favicon"
	"github.com/ostendorf-cloud/govue/middleware"
	"github.com/ostendorf-cloud/govue/themeboot"
)

const (
	routePath  = "/de/profile"
	routeLight = "#112233"
	routeDark  = "#445566"
	siteLight  = "#0f766e"
	siteDark   = "#0b1f1c"
)

func routeIcons(t *testing.T) (favicon.Icons, fstest.MapFS) {
	t.Helper()
	public := fstest.MapFS{
		favicon.SVGFile:   {Data: []byte("<svg/>")},
		favicon.PNGFile:   {Data: []byte("\x89PNG\r\n\x1a\n")},
		favicon.TouchFile: {Data: []byte("\x89PNG\r\n\x1a\n")},
	}
	icons, err := favicon.Load(public, siteLight)
	if err != nil {
		t.Fatal(err)
	}
	icons, err = icons.WithDarkThemeColor(siteDark)
	if err != nil {
		t.Fatal(err)
	}
	icons, err = icons.WithRouteThemeColors(map[string]favicon.ThemeColors{routePath: {Light: routeLight, Dark: routeDark}})
	if err != nil {
		t.Fatal(err)
	}
	return icons, public
}

// TestWithPathChoosesThePairOfThePage runs the same page through Inject,
// InjectStatic and Shell: a path with an entry gets its pair, every other
// path, and no path, the site pair.
func TestWithPathChoosesThePairOfThePage(t *testing.T) {
	icons, public := routeIcons(t)
	inject := map[string]func(opts ...themeboot.Option) string{
		"Inject": func(opts ...themeboot.Option) string {
			return string(themeboot.Inject([]byte(page), "abc", opts...))
		},
		"InjectStatic": func(opts ...themeboot.Option) string {
			return string(themeboot.InjectStatic([]byte(page), opts...))
		},
		"Shell": func(opts ...themeboot.Option) string {
			h := middleware.DefaultSecurity().Middleware(themeboot.Shell([]byte(page), opts...))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
			return rec.Body.String()
		},
	}
	tests := []struct {
		name       string
		path       themeboot.Option
		light      string
		dark       string
		notLight   string
		notDarkTag string
	}{
		{name: "route with a pair", path: themeboot.WithPath(routePath), light: routeLight, dark: routeDark, notLight: siteLight, notDarkTag: siteDark},
		{name: "route without an entry", path: themeboot.WithPath("/de/other"), light: siteLight, dark: siteDark, notLight: routeLight, notDarkTag: routeDark},
		{name: "empty path", path: themeboot.WithPath(""), light: siteLight, dark: siteDark, notLight: routeLight, notDarkTag: routeDark},
		{name: "no path option", light: siteLight, dark: siteDark, notLight: routeLight, notDarkTag: routeDark},
	}
	for name, run := range inject {
		for _, tt := range tests {
			t.Run(name+" "+tt.name, func(t *testing.T) {
				opts := []themeboot.Option{themeboot.WithFavicon(icons)}
				if tt.path != nil {
					opts = append(opts, tt.path)
				}
				got := run(opts...)
				for _, want := range []string{
					`<meta name="theme-color" content="` + tt.light + `" media="` + favicon.MediaLight + `">`,
					`<meta name="theme-color" content="` + tt.dark + `" media="` + favicon.MediaDark + `">`,
				} {
					if !strings.Contains(got, want) {
						t.Errorf("the page lacks %s: %s", want, got)
					}
				}
				for _, other := range []string{tt.notLight, tt.notDarkTag} {
					if strings.Contains(got, `content="`+other+`"`) {
						t.Errorf("the page carries the colour %s of another page: %s", other, got)
					}
				}
				if strings.Count(got, `<meta name="theme-color"`) != 2 {
					t.Errorf("want exactly two theme-color tags: %s", got)
				}
				if err := favicon.CheckPage([]byte(got), public); err != nil {
					t.Errorf("the page fails the favicon check: %v", err)
				}
			})
		}
	}
}

// TestWithPathDoesNotChangeTheScriptOrItsHash keeps one hash for every page.
func TestWithPathDoesNotChangeTheScriptOrItsHash(t *testing.T) {
	icons, _ := routeIcons(t)
	plain := []themeboot.Option{themeboot.WithFavicon(icons)}
	routed := []themeboot.Option{themeboot.WithFavicon(icons), themeboot.WithPath(routePath)}
	if themeboot.Script(plain...) != themeboot.Script(routed...) {
		t.Error("WithPath changed the boot script")
	}
	if themeboot.Hash(plain...) != themeboot.Hash(routed...) {
		t.Error("WithPath changed the hash of the boot script")
	}
	got := string(themeboot.InjectStatic([]byte(page), routed...))
	if want := themeboot.Hash(routed...); cspHash(inlineScript(t, got)) != want {
		t.Errorf("the injected script does not hash to %s", want)
	}
}

// TestShellWithPathStillRefusesAPageWithItsOwnThemeColor pins the refusal: a
// route pair never lets a page carry a second tag of its own.
func TestShellWithPathStillRefusesAPageWithItsOwnThemeColor(t *testing.T) {
	icons, _ := routeIcons(t)
	own := strings.Replace(page, "<head>", `<head><meta name="theme-color" content="#fff">`, 1)
	mustPanic(t, "Shell with WithPath", func() {
		themeboot.Shell([]byte(own), themeboot.WithFavicon(icons), themeboot.WithPath(routePath))
	})
}

func TestWithPathWithoutFaviconAddsNoMarkup(t *testing.T) {
	got := string(themeboot.InjectStatic([]byte(page), themeboot.WithPath(routePath)))
	if strings.Contains(got, `<meta name="theme-color"`) || strings.Contains(got, `rel="icon"`) {
		t.Errorf("icon markup without WithFavicon: %s", got)
	}
}
