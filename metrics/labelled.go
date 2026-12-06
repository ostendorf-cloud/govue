// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
)

// Other is the value a label takes when the value recorded is not in the set
// the label declared. It is never declared itself: it exists on every label.
const Other = "other"

const (
	// MaxLabels is the most labels one metric may carry.
	MaxLabels = 3
	// MaxLabelValues is the most values one label may declare, not counting
	// Other. The rule is about five. The cap is a hard stop for a set that
	// has grown into a free text column.
	MaxLabelValues = 10
	// MaxWideLabelValues is the most values a label may declare when it sets
	// Label.Wide, not counting Other. It is for a closed set that is larger
	// than MaxLabelValues by nature, never for free text.
	MaxWideLabelValues = 30
)

// ErrForbiddenLabel means a label name is one that would hold an unbounded or
// personal value, such as a user, an id, a token or a path.
var ErrForbiddenLabel = errors.New("metrics: forbidden label name")

// ErrInvalidLabels means a label declaration is not usable: none, too many,
// a name that is not lower case snake case, a duplicate name, or a value set
// that is empty, too large, has an empty value or repeats a value.
var ErrInvalidLabels = errors.New("metrics: invalid label declaration")

// forbiddenWords are the words a label name may never contain as a whole word
// of its snake case form, so `id`, `user_id` and `request_path` are all
// refused. Each one names a value that is new for every user, secret, address
// or request, so a series per value would fill the database.
var forbiddenWords = map[string]struct{}{
	"id": {}, "uuid": {}, "user": {}, "username": {}, "login": {}, "tenant": {},
	"account": {}, "token": {}, "secret": {}, "key": {}, "email": {},
	"address": {}, "ip": {}, "host": {}, "path": {}, "url": {}, "uri": {},
	"session": {}, "error": {}, "err": {}, "message": {},
}

var labelNamePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// Label declares one label of a metric and the values it may take. A value
// recorded that is not in Values is counted as Other, so the series count of
// a metric is fixed by its declaration and never by the input.
type Label struct {
	// Name is the label name in lower case snake case. A name that holds a
	// forbidden word, see ErrForbiddenLabel, is refused.
	Name string
	// Values is the closed set of values, at most MaxLabelValues, none empty,
	// none repeated, and not Other. With Wide it is at most
	// MaxWideLabelValues.
	Values []string
	// Wide lifts the cap on Values from MaxLabelValues to MaxWideLabelValues.
	// It is off by default and a deliberate choice for one closed set that is
	// larger than the rule of about five values, such as the kinds of a
	// service. Every other rule of a declaration still applies.
	Wide bool
}

// labelSet is the checked form of a declaration.
type labelSet struct {
	names   []string
	allowed []map[string]struct{}
}

// newLabelSet checks labels for metric and panics with an error that wraps
// ErrForbiddenLabel or ErrInvalidLabels. It runs at registration, so a bad
// declaration stops the process at startup, like a duplicate name does.
func newLabelSet(metric string, labels []Label) *labelSet {
	if len(labels) == 0 || len(labels) > MaxLabels {
		panic(fmt.Errorf("%w: %s needs 1 to %d labels, got %d",
			ErrInvalidLabels, metric, MaxLabels, len(labels)))
	}
	set := &labelSet{
		names:   make([]string, 0, len(labels)),
		allowed: make([]map[string]struct{}, 0, len(labels)),
	}
	seen := map[string]struct{}{}
	for _, label := range labels {
		if forbidden(label.Name) {
			panic(fmt.Errorf("%w: %s label %q", ErrForbiddenLabel, metric, label.Name))
		}
		if !labelNamePattern.MatchString(label.Name) {
			panic(fmt.Errorf("%w: %s label %q is not lower case snake case",
				ErrInvalidLabels, metric, label.Name))
		}
		if _, dup := seen[label.Name]; dup {
			panic(fmt.Errorf("%w: %s repeats label %q", ErrInvalidLabels, metric, label.Name))
		}
		seen[label.Name] = struct{}{}
		limit := MaxLabelValues
		if label.Wide {
			limit = MaxWideLabelValues
		}
		if len(label.Values) == 0 || len(label.Values) > limit {
			panic(fmt.Errorf("%w: %s label %q needs 1 to %d values, got %d",
				ErrInvalidLabels, metric, label.Name, limit, len(label.Values)))
		}
		values := make(map[string]struct{}, len(label.Values))
		for _, value := range label.Values {
			if value == "" || value == Other {
				panic(fmt.Errorf("%w: %s label %q declares an empty value or %q",
					ErrInvalidLabels, metric, label.Name, Other))
			}
			if _, dup := values[value]; dup {
				panic(fmt.Errorf("%w: %s label %q repeats value %q",
					ErrInvalidLabels, metric, label.Name, value))
			}
			values[value] = struct{}{}
		}
		set.names = append(set.names, label.Name)
		set.allowed = append(set.allowed, values)
	}
	return set
}

// forbidden reports whether name holds a forbidden word.
func forbidden(name string) bool {
	for word := range strings.SplitSeq(strings.ToLower(name), "_") {
		if _, ok := forbiddenWords[word]; ok {
			return true
		}
	}
	return false
}

// resolve maps values to the declared set, one value per label in
// declaration order, anything outside the set becoming Other. A count that
// differs from the declaration is a mistake in the calling code, found by its
// first run, and panics like client_golang does.
func (s *labelSet) resolve(values []string) []string {
	if len(values) != len(s.names) {
		panic(fmt.Errorf("%w: got %d label values for %d labels",
			ErrInvalidLabels, len(values), len(s.names)))
	}
	out := make([]string, len(values))
	for i, value := range values {
		if _, ok := s.allowed[i][value]; ok {
			out[i] = value
		} else {
			out[i] = Other
		}
	}
	return out
}

// CounterVec is a counter with labels from declared value sets.
type CounterVec struct {
	vec    *prometheus.CounterVec
	labels *labelSet
}

// NewCounterVec registers a counter into registry and returns it. The name
// follows the scheme `<app>_<noun>_<verb>_total`, see the package doc. labels
// are the declared labels in order, and every call of the returned value
// takes one value per label in that order. A forbidden or invalid
// declaration, or a name that is already registered, panics, like NewHTTP
// does.
func NewCounterVec(registry prometheus.Registerer, name, help string, labels ...Label) *CounterVec {
	set := newLabelSet(name, labels)
	vec := prometheus.NewCounterVec(prometheus.CounterOpts{Name: name, Help: help}, set.names)
	registry.MustRegister(vec)
	return &CounterVec{vec: vec, labels: set}
}

// Inc adds one to the series of values.
func (c *CounterVec) Inc(values ...string) {
	c.vec.WithLabelValues(c.labels.resolve(values)...).Inc()
}

// Add adds n to the series of values. n must not be negative.
func (c *CounterVec) Add(n float64, values ...string) {
	c.vec.WithLabelValues(c.labels.resolve(values)...).Add(n)
}

// GaugeVec is a gauge with labels from declared value sets.
type GaugeVec struct {
	vec    *prometheus.GaugeVec
	labels *labelSet
}

// NewGaugeVec registers a gauge into registry and returns it. The rules of
// NewCounterVec apply. A gauge name has no _total suffix.
func NewGaugeVec(registry prometheus.Registerer, name, help string, labels ...Label) *GaugeVec {
	set := newLabelSet(name, labels)
	vec := prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: name, Help: help}, set.names)
	registry.MustRegister(vec)
	return &GaugeVec{vec: vec, labels: set}
}

// Set sets the series of values to v.
func (g *GaugeVec) Set(v float64, values ...string) {
	g.vec.WithLabelValues(g.labels.resolve(values)...).Set(v)
}

// Add adds n, which may be negative, to the series of values.
func (g *GaugeVec) Add(n float64, values ...string) {
	g.vec.WithLabelValues(g.labels.resolve(values)...).Add(n)
}

// Inc adds one to the series of values.
func (g *GaugeVec) Inc(values ...string) {
	g.vec.WithLabelValues(g.labels.resolve(values)...).Inc()
}

// Dec subtracts one from the series of values.
func (g *GaugeVec) Dec(values ...string) {
	g.vec.WithLabelValues(g.labels.resolve(values)...).Dec()
}

// HistogramVec is a histogram with labels from declared value sets.
type HistogramVec struct {
	vec    *prometheus.HistogramVec
	labels *labelSet
}

// NewHistogramVec registers a histogram into registry and returns it. The
// rules of NewCounterVec apply. buckets are the upper bounds in increasing
// order, nil for the default buckets, 5ms to 10s, which suit a duration in
// seconds. Name a duration with the `_seconds` suffix and a size with
// `_bytes`.
func NewHistogramVec(registry prometheus.Registerer, name, help string, buckets []float64, labels ...Label) *HistogramVec {
	set := newLabelSet(name, labels)
	vec := prometheus.NewHistogramVec(histogramOpts(name, help, buckets), set.names)
	registry.MustRegister(vec)
	return &HistogramVec{vec: vec, labels: set}
}

// histogramOpts is the bucket handling both histogram helpers share: nil
// buckets mean prometheus.DefBuckets.
func histogramOpts(name, help string, buckets []float64) prometheus.HistogramOpts {
	if buckets == nil {
		buckets = prometheus.DefBuckets
	}
	return prometheus.HistogramOpts{Name: name, Help: help, Buckets: buckets}
}

// NewHistogram registers a histogram with no labels into registry and returns
// the function that records one observation. The buckets and the name rules
// are those of NewHistogramVec. A name that is already registered panics, like
// NewCounter does.
func NewHistogram(registry prometheus.Registerer, name, help string, buckets []float64) func(v float64) {
	histogram := prometheus.NewHistogram(histogramOpts(name, help, buckets))
	registry.MustRegister(histogram)
	return histogram.Observe
}

// Observe records v in the series of values.
func (h *HistogramVec) Observe(v float64, values ...string) {
	h.vec.WithLabelValues(h.labels.resolve(values)...).Observe(v)
}
