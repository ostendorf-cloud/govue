// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"errors"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

// panicError runs f and returns the error it panicked with, nil when it did
// not panic. A panic with anything but an error fails the test.
func panicError(t *testing.T, f func()) (err error) {
	t.Helper()
	defer func() {
		switch r := recover().(type) {
		case nil:
		case error:
			err = r
		default:
			t.Fatalf("panic value is %T, want error", r)
		}
	}()
	f()
	return nil
}

func TestNewCounterVec_OutsideTheSetIsOther(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	counter := NewCounterVec(registry, "demo_secrets_created_total", "Secrets created.",
		Label{Name: "kind", Values: []string{"text", "file"}},
		Label{Name: "result", Values: []string{"ok", "error"}},
	)

	counter.Inc("text", "ok")
	counter.Add(2, "text", "ok")
	counter.Inc("file", "error")
	// None of these is declared, so every one lands in other.
	counter.Inc("image", "ok")
	counter.Inc("", "ok")
	counter.Inc("TEXT", "ok")
	counter.Inc("file", Other)

	want := `
# HELP demo_secrets_created_total Secrets created.
# TYPE demo_secrets_created_total counter
demo_secrets_created_total{kind="file",result="error"} 1
demo_secrets_created_total{kind="file",result="other"} 1
demo_secrets_created_total{kind="other",result="ok"} 3
demo_secrets_created_total{kind="text",result="ok"} 3
`
	if err := testutil.GatherAndCompare(registry, strings.NewReader(want), "demo_secrets_created_total"); err != nil {
		t.Fatal(err)
	}
}

func TestNewCounterVec_SeriesCountStaysBounded(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	counter := NewCounterVec(registry, "demo_requests_total", "Requests.",
		Label{Name: "kind", Values: []string{"a", "b"}})

	for i := range 1000 {
		counter.Inc(strings.Repeat("x", i))
	}

	// a and b are never recorded, so only other exists.
	if got := testutil.CollectAndCount(counter.vec); got != 1 {
		t.Fatalf("series = %d, want 1", got)
	}
}

func TestNewGaugeVec(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	gauge := NewGaugeVec(registry, "demo_queue_depth", "Jobs waiting.",
		Label{Name: "queue", Values: []string{"mail", "render"}})

	gauge.Set(5, "mail")
	gauge.Inc("mail")
	gauge.Dec("render")
	gauge.Add(2.5, "render")
	gauge.Set(9, "unknown")

	want := `
# HELP demo_queue_depth Jobs waiting.
# TYPE demo_queue_depth gauge
demo_queue_depth{queue="mail"} 6
demo_queue_depth{queue="other"} 9
demo_queue_depth{queue="render"} 1.5
`
	if err := testutil.GatherAndCompare(registry, strings.NewReader(want), "demo_queue_depth"); err != nil {
		t.Fatal(err)
	}
}

func TestNewHistogramVec(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	histogram := NewHistogramVec(registry, "demo_render_duration_seconds", "Render time.",
		[]float64{0.1, 1}, Label{Name: "format", Values: []string{"png", "svg"}})

	histogram.Observe(0.05, "png")
	histogram.Observe(0.5, "png")
	histogram.Observe(2, "gif")

	want := `
# HELP demo_render_duration_seconds Render time.
# TYPE demo_render_duration_seconds histogram
demo_render_duration_seconds_bucket{format="other",le="0.1"} 0
demo_render_duration_seconds_bucket{format="other",le="1"} 0
demo_render_duration_seconds_bucket{format="other",le="+Inf"} 1
demo_render_duration_seconds_sum{format="other"} 2
demo_render_duration_seconds_count{format="other"} 1
demo_render_duration_seconds_bucket{format="png",le="0.1"} 1
demo_render_duration_seconds_bucket{format="png",le="1"} 2
demo_render_duration_seconds_bucket{format="png",le="+Inf"} 2
demo_render_duration_seconds_sum{format="png"} 0.55
demo_render_duration_seconds_count{format="png"} 2
`
	if err := testutil.GatherAndCompare(registry, strings.NewReader(want), "demo_render_duration_seconds"); err != nil {
		t.Fatal(err)
	}
}

func TestNewHistogramVec_DefaultBuckets(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	histogram := NewHistogramVec(registry, "demo_job_duration_seconds", "Job time.", nil,
		Label{Name: "job", Values: []string{"sync"}})
	histogram.Observe(0.01, "sync")

	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	got := len(families[0].GetMetric()[0].GetHistogram().GetBucket())
	if want := len(prometheus.DefBuckets); got != want {
		t.Fatalf("buckets = %d, want %d", got, want)
	}
}

func TestRegistration_RejectsForbiddenLabelNames(t *testing.T) {
	t.Parallel()

	for _, name := range []string{
		"id", "user", "email", "token", "ip", "path",
		"tenant", "account", "secret", "key", "error", "url",
		"ID", "Email",
		"user_id", "secret_id", "client_ip", "request_path", "error_text",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			label := Label{Name: name, Values: []string{"a"}}
			for kind, register := range map[string]func(prometheus.Registerer){
				"counter":   func(r prometheus.Registerer) { NewCounterVec(r, "demo_total", "Demo.", label) },
				"gauge":     func(r prometheus.Registerer) { NewGaugeVec(r, "demo", "Demo.", label) },
				"histogram": func(r prometheus.Registerer) { NewHistogramVec(r, "demo_seconds", "Demo.", nil, label) },
			} {
				registry := prometheus.NewRegistry()
				err := panicError(t, func() { register(registry) })
				if !errors.Is(err, ErrForbiddenLabel) {
					t.Errorf("%s: err = %v, want ErrForbiddenLabel", kind, err)
				}
				families, gatherErr := registry.Gather()
				if gatherErr != nil || len(families) != 0 {
					t.Errorf("%s: a refused metric was registered", kind)
				}
			}
		})
	}
}

func TestRegistration_AcceptsBoundedLabelNames(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"result", "kind", "status", "method", "route", "format", "provider"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := panicError(t, func() {
				NewCounterVec(prometheus.NewRegistry(), "demo_total", "Demo.",
					Label{Name: name, Values: []string{"a"}})
			})
			if err != nil {
				t.Fatalf("err = %v, want none", err)
			}
		})
	}
}

func TestRegistration_RejectsInvalidDeclarations(t *testing.T) {
	t.Parallel()

	many := make([]string, MaxLabelValues+1)
	for i := range many {
		many[i] = string(rune('a' + i))
	}

	for _, tc := range []struct {
		name   string
		labels []Label
	}{
		{"no label", nil},
		{"four labels", []Label{
			{Name: "a", Values: []string{"x"}},
			{Name: "b", Values: []string{"x"}},
			{Name: "c", Values: []string{"x"}},
			{Name: "d", Values: []string{"x"}},
		}},
		{"upper case name", []Label{{Name: "Kind", Values: []string{"x"}}}},
		{"name with a dash", []Label{{Name: "a-b", Values: []string{"x"}}}},
		{"reserved prefix", []Label{{Name: "__kind", Values: []string{"x"}}}},
		{"empty name", []Label{{Name: "", Values: []string{"x"}}}},
		{"repeated name", []Label{{Name: "kind", Values: []string{"x"}}, {Name: "kind", Values: []string{"y"}}}},
		{"no values", []Label{{Name: "kind"}}},
		{"too many values", []Label{{Name: "kind", Values: many}}},
		{"empty value", []Label{{Name: "kind", Values: []string{""}}}},
		{"declared other", []Label{{Name: "kind", Values: []string{Other}}}},
		{"repeated value", []Label{{Name: "kind", Values: []string{"x", "x"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := panicError(t, func() {
				NewCounterVec(prometheus.NewRegistry(), "demo_total", "Demo.", tc.labels...)
			})
			if !errors.Is(err, ErrInvalidLabels) {
				t.Fatalf("err = %v, want ErrInvalidLabels", err)
			}
		})
	}
}

func TestRegistration_AcceptsThreeLabelsAndTheMostValues(t *testing.T) {
	t.Parallel()

	values := make([]string, MaxLabelValues)
	for i := range values {
		values[i] = string(rune('a' + i))
	}
	err := panicError(t, func() {
		NewCounterVec(prometheus.NewRegistry(), "demo_total", "Demo.",
			Label{Name: "one", Values: values},
			Label{Name: "two", Values: values},
			Label{Name: "three", Values: values})
	})
	if err != nil {
		t.Fatalf("err = %v, want none", err)
	}
}

func distinctValues(n int) []string {
	values := make([]string, n)
	for i := range values {
		values[i] = string(rune('a' + i))
	}
	return values
}

func TestRegistration_WideLabel(t *testing.T) {
	t.Parallel()

	register := func(values []string, wide bool) error {
		return panicError(t, func() {
			NewCounterVec(prometheus.NewRegistry(), "demo_total", "Demo.",
				Label{Name: "kind", Values: values, Wide: wide})
		})
	}

	if err := register(distinctValues(MaxWideLabelValues), true); err != nil {
		t.Fatalf("wide label at its bound: err = %v, want none", err)
	}
	if err := register(distinctValues(MaxWideLabelValues+1), true); !errors.Is(err, ErrInvalidLabels) {
		t.Fatalf("wide label one past its bound: err = %v, want ErrInvalidLabels", err)
	}
	// Without the option the default cap is unchanged.
	if err := register(distinctValues(MaxLabelValues), false); err != nil {
		t.Fatalf("default label at the cap: err = %v, want none", err)
	}
	if err := register(distinctValues(MaxLabelValues+1), false); !errors.Is(err, ErrInvalidLabels) {
		t.Fatalf("default label one past the cap: err = %v, want ErrInvalidLabels", err)
	}
	// Wide lifts the count only: the other rules still hold.
	if err := panicError(t, func() {
		NewCounterVec(prometheus.NewRegistry(), "demo_total", "Demo.",
			Label{Name: "kind", Values: []string{"x", "x"}, Wide: true})
	}); !errors.Is(err, ErrInvalidLabels) {
		t.Fatalf("wide repeated value: err = %v, want ErrInvalidLabels", err)
	}
	if err := panicError(t, func() {
		NewCounterVec(prometheus.NewRegistry(), "demo_total", "Demo.",
			Label{Name: "user", Values: []string{"x"}, Wide: true})
	}); !errors.Is(err, ErrForbiddenLabel) {
		t.Fatalf("wide forbidden name: err = %v, want ErrForbiddenLabel", err)
	}
}

func TestNewHistogram(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	observe := NewHistogram(registry, "demo_body_bytes", "Body size.", []float64{10, 100})
	observe(5)
	observe(50)

	const want = `
# HELP demo_body_bytes Body size.
# TYPE demo_body_bytes histogram
demo_body_bytes_bucket{le="10"} 1
demo_body_bytes_bucket{le="100"} 2
demo_body_bytes_bucket{le="+Inf"} 2
demo_body_bytes_sum 55
demo_body_bytes_count 2
`
	if err := testutil.GatherAndCompare(registry, strings.NewReader(want), "demo_body_bytes"); err != nil {
		t.Fatal(err)
	}
}

func TestNewHistogram_DefaultBuckets(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	NewHistogram(registry, "demo_job_duration_seconds", "Job time.", nil)(0.01)

	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	got := len(families[0].GetMetric()[0].GetHistogram().GetBucket())
	if want := len(prometheus.DefBuckets); got != want {
		t.Fatalf("buckets = %d, want %d", got, want)
	}
}

func TestNewHistogram_DuplicateNamePanics(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	NewHistogram(registry, "demo_seconds", "Demo.", nil)
	if err := panicError(t, func() { NewHistogram(registry, "demo_seconds", "Demo.", nil) }); err == nil {
		t.Fatal("a second registration of the same name did not panic")
	}
}

func TestRegistration_DuplicateNamePanics(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	label := Label{Name: "kind", Values: []string{"a"}}
	NewCounterVec(registry, "demo_total", "Demo.", label)

	if err := panicError(t, func() { NewCounterVec(registry, "demo_total", "Demo.", label) }); err == nil {
		t.Fatal("a second registration of the same name did not panic")
	}
}

func TestVec_WrongValueCountPanics(t *testing.T) {
	t.Parallel()

	counter := NewCounterVec(prometheus.NewRegistry(), "demo_total", "Demo.",
		Label{Name: "kind", Values: []string{"a"}},
		Label{Name: "result", Values: []string{"ok"}})

	for _, values := range [][]string{nil, {"a"}, {"a", "ok", "ok"}} {
		err := panicError(t, func() { counter.Inc(values...) })
		if !errors.Is(err, ErrInvalidLabels) {
			t.Errorf("values %q: err = %v, want ErrInvalidLabels", values, err)
		}
	}
}
