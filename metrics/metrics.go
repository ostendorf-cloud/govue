// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

// Package metrics counts and times HTTP requests and serves them for
// scraping.
//
// Every series is labelled by the route pattern, never by the raw path: a
// path carries ids and tokens, so it would create a new series per request
// and fill the database with cardinality nobody can query. The method label
// is bounded the same way: the nine standard methods keep their name and any
// other value is counted as OTHER.
//
// This package provides the shared registry, the HTTP instrumentation and the
// helpers an application records its own metrics through, so no application
// imports client_golang.
//
// # Names
//
// A metric name is snake case. An application metric reads
// `<app>_<noun>_<verb>_total` for a counter, with the repository name as the
// app prefix, such as `qrcodes_created_total`. A gauge has no `_total`, a
// duration ends in `_seconds` and a size in `_bytes`. The shared names keep no
// app prefix: `http_*`, `analytics_*` and `mail_*`.
//
// # Labels
//
// NewCounterVec, NewGaugeVec and NewHistogramVec take Labels, each with the
// closed set of values it may hold. A value outside the set is recorded as
// Other, so the number of series is fixed by the declaration and never by the
// input. A metric has at most MaxLabels labels, and a label has about five
// values and at most MaxLabelValues. A closed set that is larger by nature may
// set Label.Wide, which raises the most to MaxWideLabelValues and nothing
// else. A metric with no label at all is NewCounter, NewCounterFunc and
// NewHistogram.
//
// A label is never a user, tenant, account, token, secret id, key, email, IP
// address, path or error text: each is new for every user or request. Such a
// name is refused at registration with ErrForbiddenLabel, as is any name that
// holds one of those words, such as `user_id`. Put the detail in the log and
// keep the label to a result or a kind.
//
// WrapSender counts the mails of a mail.Sender as
// `mail_messages_total{result}`. It makes this package import mail, and with
// it envconf and ratelimit.
package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// unmatchedRoute is the label used when a request never matched a mux
// pattern, so an unregistered path or a probe cannot create a new series.
const unmatchedRoute = "unmatched"

// otherMethod is the label used for a request method outside the standard
// set, so the method label takes one of ten values and no more.
const otherMethod = "OTHER"

// methodLabel is the value of the method label for method: the method itself
// when it is one of the nine standard HTTP methods, otherMethod for anything
// else. A method is free text on the wire, so the raw value is not a bounded
// label.
func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions,
		http.MethodConnect, http.MethodTrace:
		return method
	default:
		return otherMethod
	}
}

// Registry is the registry type NewRegistry returns. It is an alias, so a
// package that hands a registry on, such as frontend.Server.Registry, names
// it without importing client_golang, and every function here that takes a
// prometheus.Registerer takes a *Registry.
type Registry = prometheus.Registry

// NewRegistry is a registry holding the Go runtime and process collectors,
// the two every app wants and nothing more.
func NewRegistry() *Registry {
	registry := prometheus.NewRegistry()
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	return registry
}

// Handler serves gatherer's metrics for a scraper.
func Handler(gatherer prometheus.Gatherer) http.Handler {
	return promhttp.HandlerFor(gatherer, promhttp.HandlerOpts{
		// A broken collector must not take the whole scrape down.
		ErrorHandling: promhttp.ContinueOnError,
	})
}

// NewCounter registers a counter with no labels into registry and returns the
// function that adds one to it. It exists so a package that must report an
// event, such as analytics.Options.OnDrop, needs no dependency on Prometheus:
// the application passes the returned function. The name is registered as
// given, so it follows the Prometheus convention of a _total suffix. A name
// that is already registered panics, like NewHTTP does.
func NewCounter(registry prometheus.Registerer, name, help string) func() {
	counter := prometheus.NewCounter(prometheus.CounterOpts{Name: name, Help: help})
	registry.MustRegister(counter)
	return counter.Inc
}

// NewCounterFunc registers a counter with no labels into registry whose value
// is read from value at every scrape. It is for a count a package keeps
// itself, such as analytics.Client.Stats().Dropped, so the package needs no
// dependency on Prometheus and the application no callback of its own.
// value must never decrease. A name that is already registered panics, like
// NewCounter does.
func NewCounterFunc(registry prometheus.Registerer, name, help string, value func() float64) {
	registry.MustRegister(prometheus.NewCounterFunc(prometheus.CounterOpts{Name: name, Help: help}, value))
}

// HTTP holds the request metrics of one app.
type HTTP struct {
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	inFlight prometheus.Gauge
	now      func() time.Time
}

// NewHTTP registers the request metrics into registry, so a test can build a
// fresh one and nothing lands in the global default registry.
func NewHTTP(registry prometheus.Registerer) *HTTP {
	labels := []string{"method", "route", "status"}
	h := &HTTP{
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "Requests answered, by method, route pattern and status.",
		}, labels),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "http_request_duration_seconds",
			Help: "Time to answer a request, by method, route pattern and status.",
			// The default buckets, 5ms to 10s, which is the range a web
			// request lives in.
			Buckets: prometheus.DefBuckets,
		}, labels),
		inFlight: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "http_requests_in_flight",
			Help: "Requests being handled right now.",
		}),
		now: time.Now,
	}
	registry.MustRegister(h.requests, h.duration, h.inFlight)
	return h
}

// Middleware counts and times what passes through it, labelled by the route
// pattern matched for the request, never the raw path, and by the request
// method when it is a standard one, otherwise OTHER.
//
// The pattern comes from r.Pattern, which a http.ServeMux sets while
// matching, before it calls the final handler. It is only populated once
// next.ServeHTTP has returned, so this middleware must wrap the mux rather
// than sit inside it.
//
// A middleware that answers a request itself, such as a rate limiter,
// still has to run inside the mux for this one to see its real route: see
// example/ for why that needs a second, per-handler chain rather than one
// flat chain.
func (h *HTTP) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.inFlight.Inc()
		defer h.inFlight.Dec()

		start := h.now()
		rec := &statusWriter{ResponseWriter: w, status: http.StatusOK}

		// Deferred, so a panicking request is counted as the 500 it will be
		// answered with instead of disappearing from the metrics. observe
		// guards against running twice: once here, once from the normal
		// return below.
		counted := false
		observe := func(status int) {
			if counted {
				return
			}
			counted = true
			route := r.Pattern
			if route == "" {
				route = unmatchedRoute
			}
			labels := prometheus.Labels{
				"method": methodLabel(r.Method),
				"route":  route,
				"status": strconv.Itoa(status),
			}
			h.requests.With(labels).Inc()
			h.duration.With(labels).Observe(h.now().Sub(start).Seconds())
		}
		defer func() {
			observe(http.StatusInternalServerError)
		}()

		next.ServeHTTP(rec, r)
		observe(rec.status)
	})
}

// statusWriter wraps a http.ResponseWriter to capture the status code for
// the metrics above. It defaults to 200 when the handler calls Write without
// an explicit WriteHeader first, exactly as the real response would. It
// exposes the wrapped writer through Unwrap, so http.ResponseController can
// reach a capability such as Flush or SetWriteDeadline straight through it,
// matching middleware.statusWriter.
type statusWriter struct {
	http.ResponseWriter
	status int
}

// WriteHeader captures the status code before passing it through.
func (w *statusWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// Unwrap exposes the real http.ResponseWriter so http.ResponseController can
// reach a capability such as Flush or SetWriteDeadline straight through this
// wrapper.
func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
