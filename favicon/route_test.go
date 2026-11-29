// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package favicon_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/govue/favicon"
	"github.com/ostendorf-cloud/govue/internal/configtext/configtexttest"
)

const (
	routeLight = "#112233"
	routeDark  = "#445566"
)

func tag(color, media string) string {
	return `<meta name="theme-color" content="` + color + `" media="` + media + `">`
}

func TestLinksForWritesThePairOfARoute(t *testing.T) {
	site, _ := darkIcons(t)
	siteDark, err := site.WithDarkThemeColor("#000")
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]favicon.ThemeColors{"/de/profile": {Light: routeLight, Dark: routeDark}}

	tests := []struct {
		name  string
		icons favicon.Icons
		path  string
		want  []string
		other []string
	}{
		{
			name:  "route with a pair, site with a pair",
			icons: siteDark, path: "/de/profile",
			want:  []string{tag(routeLight, favicon.MediaLight), tag(routeDark, favicon.MediaDark)},
			other: []string{"#ffffff", "#000"},
		},
		{
			name:  "route with a pair, site with one colour",
			icons: site, path: "/de/profile",
			want:  []string{tag(routeLight, favicon.MediaLight), tag(routeDark, favicon.MediaDark)},
			other: []string{"#ffffff"},
		},
		{
			name:  "route without an entry takes the site pair",
			icons: siteDark, path: "/de/other",
			want:  []string{tag("#ffffff", favicon.MediaLight), tag("#000", favicon.MediaDark)},
			other: []string{routeLight, routeDark},
		},
		{
			name:  "route without an entry, site with one colour",
			icons: site, path: "/de/other",
			want:  []string{`<meta name="theme-color" content="#ffffff">`},
			other: []string{routeLight, routeDark, "media="},
		},
		{
			name:  "empty path takes the site pair",
			icons: siteDark, path: "",
			want:  []string{tag("#ffffff", favicon.MediaLight), tag("#000", favicon.MediaDark)},
			other: []string{routeLight, routeDark},
		},
		{
			name:  "the match is exact, a slash form is another path",
			icons: siteDark, path: "/de/profile/",
			want:  []string{tag("#ffffff", favicon.MediaLight)},
			other: []string{routeLight, routeDark},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			icons, err := tt.icons.WithRouteThemeColors(routes)
			if err != nil {
				t.Fatal(err)
			}
			links := icons.LinksFor(tt.path)
			for _, want := range tt.want {
				if !strings.Contains(links, want) {
					t.Errorf("LinksFor(%q) lacks %s:\n%s", tt.path, want, links)
				}
			}
			for _, other := range tt.other {
				if strings.Contains(links, other) {
					t.Errorf("LinksFor(%q) holds %s:\n%s", tt.path, other, links)
				}
			}
			if strings.Count(links, `<meta name="theme-color"`) == 0 || strings.Count(links, `rel="icon"`) != 2 ||
				!strings.Contains(links, `rel="apple-touch-icon"`) {
				t.Errorf("LinksFor(%q) lost the icon links or the tag:\n%s", tt.path, links)
			}
		})
	}
}

func TestLinksIgnoresTheRoutes(t *testing.T) {
	site, _ := darkIcons(t)
	icons, err := site.WithRouteThemeColors(map[string]favicon.ThemeColors{"/a": {Light: routeLight, Dark: routeDark}})
	if err != nil {
		t.Fatal(err)
	}
	if icons.Links() != site.Links() {
		t.Errorf("Links changed with the routes:\n%s", icons.Links())
	}
}

func TestWithRouteThemeColorsRefusesABadColourWithoutQuotingIt(t *testing.T) {
	site, _ := darkIcons(t)
	const secret = "hunter2"
	tests := []struct {
		name string
		pair favicon.ThemeColors
	}{
		{"light", favicon.ThemeColors{Light: secret, Dark: routeDark}},
		{"dark", favicon.ThemeColors{Light: routeLight, Dark: "#" + secret}},
		{"both", favicon.ThemeColors{Light: "red", Dark: `#000" onload="` + secret}},
		{"missing dark", favicon.ThemeColors{Light: routeLight}},
		{"missing light", favicon.ThemeColors{Dark: routeDark}},
		{"short", favicon.ThemeColors{Light: "#12345", Dark: routeDark}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := site.WithRouteThemeColors(map[string]favicon.ThemeColors{"/ok": {Light: routeLight, Dark: routeDark}, "/" + secret: tt.pair})
			if !errors.Is(err, favicon.ErrThemeColor) {
				t.Fatalf("error = %v, want ErrThemeColor", err)
			}
			configtexttest.AssertHidden(t, err, secret, "route theme colours")
		})
	}
}

func TestWithRouteThemeColorsKeepsTheIconsItWasCalledOn(t *testing.T) {
	site, _ := darkIcons(t)
	routes := map[string]favicon.ThemeColors{"/a": {Light: routeLight, Dark: routeDark}}
	icons, err := site.WithRouteThemeColors(routes)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(site.LinksFor("/a"), routeLight) {
		t.Error("WithRouteThemeColors changed the icons it was called on")
	}
	// The map is copied: a later change to routes does not reach the icons.
	routes["/a"] = favicon.ThemeColors{Light: "#000", Dark: "#fff"}
	routes["/b"] = favicon.ThemeColors{Light: "#000", Dark: "#fff"}
	if got := icons.LinksFor("/a"); !strings.Contains(got, routeLight) {
		t.Errorf("a later change to the map reached the icons:\n%s", got)
	}
	if got := icons.LinksFor("/b"); strings.Contains(got, `content="#fff"`) {
		t.Errorf("a later entry reached the icons:\n%s", got)
	}
}

func TestWithRouteThemeColorsAcceptsNoRoutes(t *testing.T) {
	site, _ := darkIcons(t)
	for _, routes := range []map[string]favicon.ThemeColors{nil, {}} {
		icons, err := site.WithRouteThemeColors(routes)
		if err != nil {
			t.Fatal(err)
		}
		if icons.LinksFor("/a") != site.Links() {
			t.Errorf("LinksFor changed without routes:\n%s", icons.LinksFor("/a"))
		}
	}
}

// This declaration fails to compile when Icons stops being comparable, which
// would break == and a map key in consumer code.
var _ = map[favicon.Icons]struct{}{}

func TestIconsStayComparable(t *testing.T) {
	site, _ := darkIcons(t)
	one, err := site.WithRouteThemeColors(map[string]favicon.ThemeColors{"/a": {Light: routeLight, Dark: routeDark}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := site.WithRouteThemeColors(map[string]favicon.ThemeColors{"/b": {Light: routeLight, Dark: routeDark}})
	if err != nil {
		t.Fatal(err)
	}
	recolored, err := site.WithDarkThemeColor("#000")
	if err != nil {
		t.Fatal(err)
	}
	copied := one
	routedAndRecolored, err := one.WithDarkThemeColor("#000")
	if err != nil {
		t.Fatal(err)
	}
	again, err := one.WithDarkThemeColor("#000")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		a, b favicon.Icons
		want bool
	}{
		{"without routes, same value", site, site, true},
		{"with routes, a copy", one, copied, true},
		{"with routes and a colour, built twice", routedAndRecolored, again, true},
		{"routes against none", one, site, false},
		{"other routes", one, other, false},
		{"other dark colour", site, recolored, false},
		{"dark colour on routes", one, routedAndRecolored, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.a == tt.b; got != tt.want {
				t.Errorf("a == b is %v, want %v", got, tt.want)
			}
		})
	}

	seen := map[favicon.Icons]string{one: "one", other: "other"}
	if seen[copied] != "one" || seen[other] != "other" || seen[site] != "" {
		t.Errorf("Icons as a map key gave %q, %q, %q", seen[copied], seen[other], seen[site])
	}
}

func TestPageWithARoutePairPassesTheChecks(t *testing.T) {
	site, public := darkIcons(t)
	icons, err := site.WithRouteThemeColors(map[string]favicon.ThemeColors{"/a": {Light: routeLight, Dark: routeDark}})
	if err != nil {
		t.Fatal(err)
	}
	page := []byte("<html><head>" + icons.LinksFor("/a") + "</head></html>")
	if err := favicon.CheckPage(page, public); err != nil {
		t.Errorf("CheckPage refuses the route pair: %v", err)
	}
	if !favicon.Present(page) {
		t.Error("Present misses the route pair")
	}
}
