// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package frontend_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/govue/frontend"
)

func TestHTTPMiddlewareCountsASiteRouteByItsPattern(t *testing.T) {
	site := func(t *testing.T) *frontend.Server {
		s, err := frontend.New(testConfig(buildOf(routes), io.Discard))
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		return s
	}
	app := func(t *testing.T) *frontend.Server { return newApp(t, nil) }

	for name, build := range map[string]func(*testing.T) *frontend.Server{
		"prerendered site": site,
		"app mode":         app,
	} {
		t.Run(name, func(t *testing.T) {
			s := build(t)
			mux := http.NewServeMux()
			mux.Handle("GET /contact.vcf/{id}", s.HTTPMiddleware()(http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })))
			mux.Handle("/", s.Handler())

			const rawID = "visitor-42"
			if res := do(t, mux, http.MethodGet, "/contact.vcf/"+rawID, nil); res.StatusCode != http.StatusTeapot {
				t.Fatalf("GET /contact.vcf/{id} = %d, want %d", res.StatusCode, http.StatusTeapot)
			}

			got := scrape(t, s)
			var line string
			for _, l := range strings.Split(got, "\n") {
				if strings.HasPrefix(l, "http_requests_total{") && strings.Contains(l, `route="GET /contact.vcf/{id}"`) {
					line = l
				}
			}
			if line == "" {
				t.Fatalf("the scrape lacks http_requests_total for the site route:\n%s", got)
			}
			for _, want := range []string{`method="GET"`, `status="418"`} {
				if !strings.Contains(line, want) {
					t.Errorf("%q lacks %s", line, want)
				}
			}
			if strings.Contains(got, rawID) {
				t.Errorf("the scrape holds the raw path value:\n%s", got)
			}
		})
	}
}

func TestHTTPMiddlewareLeavesTheHandlerCountingUnchanged(t *testing.T) {
	s := newServer(t)
	_ = s.HTTPMiddleware()
	_ = body(t, visit(t, s.Handler(), "/de/", nil))

	got := scrape(t, s)
	if !strings.Contains(got, `route="GET /de/{$}"`) {
		t.Errorf("a request through Handler is not counted by its pattern:\n%s", got)
	}
}
