// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package frontend_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/govue/frontend"
	"github.com/ostendorf-cloud/govue/metrics"
)

// scrape returns the body of GET /metrics on the metrics handler of s.
func scrape(t *testing.T, s *frontend.Server) string {
	t.Helper()
	res := do(t, s.MetricsHandler(), http.MethodGet, "/metrics", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /metrics = %d, want 200", res.StatusCode)
	}
	return body(t, res)
}

func TestSiteMetricsAppearOnTheMetricsHandler(t *testing.T) {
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
			count := metrics.NewCounter(s.Registry(), "site_downloads_total", "Downloads of the site's file.")
			byKind := metrics.NewCounterVec(s.Registry(), "site_cards_saved_total", "Cards saved, by kind.",
				metrics.Label{Name: "kind", Values: []string{"vcf", "qr"}})

			// A scrape before the first event already lists the plain counter.
			if got := scrape(t, s); !strings.Contains(got, "site_downloads_total 0") {
				t.Errorf("the scrape lacks the counter at zero:\n%s", got)
			}

			count()
			count()
			byKind.Inc("vcf")
			byKind.Inc("unknown")
			got := scrape(t, s)
			for _, want := range []string{
				"site_downloads_total 2",
				`site_cards_saved_total{kind="vcf"} 1`,
				`site_cards_saved_total{kind="other"} 1`,
				// The metrics of the frontend itself stay on the same endpoint.
				"go_goroutines",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("the scrape lacks %q:\n%s", want, got)
				}
			}
		})
	}
}

func TestSiteMetricsShareTheRegistryWithTheRequestMetrics(t *testing.T) {
	s := newServer(t)
	metrics.NewCounter(s.Registry(), "site_events_total", "Events.")()
	_ = body(t, visit(t, s.Handler(), "/de/", nil))

	got := scrape(t, s)
	for _, want := range []string{"site_events_total 1", `route="GET /de/{$}"`} {
		if !strings.Contains(got, want) {
			t.Errorf("the scrape lacks %q:\n%s", want, got)
		}
	}
}

func TestRegistryIsTheSameOnEveryCall(t *testing.T) {
	s := newServer(t)
	first := s.Registry()
	if first == nil {
		t.Fatal("Registry is nil")
	}
	if second := s.Registry(); second != first {
		t.Error("Registry returns another registry on a second call")
	}
	if other := newServer(t); other.Registry() == first {
		t.Error("two servers share one registry")
	}
}

func TestSiteMetricsLeaveTheFrontendDefaultsUnchanged(t *testing.T) {
	// Without Registry nothing of a site is on the scrape, and the drop
	// counter stays tied to the analytics client.
	plain := scrape(t, newServer(t))
	if strings.Contains(plain, "site_") {
		t.Errorf("a frontend without site metrics lists one:\n%s", plain)
	}
	if strings.Contains(plain, "analytics_views_dropped_total") {
		t.Error("a frontend without analytics reports a drop counter")
	}

	cfg := testConfig(buildOf(routes), io.Discard)
	cfg.Analytics = newViews(t, &fakeUmami{}, 4)
	s, err := frontend.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	metrics.NewCounter(s.Registry(), "site_events_total", "Events.")()
	got := scrape(t, s)
	for _, want := range []string{"analytics_views_dropped_total 0", "site_events_total 1"} {
		if !strings.Contains(got, want) {
			t.Errorf("the scrape lacks %q:\n%s", want, got)
		}
	}
}

func TestRegisteringAFrontendNameAgainPanics(t *testing.T) {
	s := newServer(t)
	defer func() {
		if recover() == nil {
			t.Error("registering http_requests_total a second time did not panic")
		}
	}()
	metrics.NewCounter(s.Registry(), "http_requests_total", "A duplicate.")
}
