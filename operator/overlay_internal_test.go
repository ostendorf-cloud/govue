// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"testing"
	"testing/fstest"
)

// TestWithFiles_oneLayer pins that Fill and Inject on one build share one
// overlay over the build they were given, whatever the order.
func TestWithFiles_oneLayer(t *testing.T) {
	t.Parallel()

	o := Operator{
		Name:       "Example Operator",
		Street:     "Example Street 1",
		PostalCode: "12345",
		City:       "Example City",
		Email:      "operator@example.com",
	}
	build := fstest.MapFS{
		"a.html": {Data: []byte(`<meta content="__P__"><p>__GOVUE_OPERATOR_NAME__</p>`)},
		"b.html": {Data: []byte(`<p>__GOVUE_OPERATOR_CITY__</p>`)},
	}
	injected, err := o.Inject(build, "__P__", "a.html")
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.Fill(injected, "a.html", "b.html")
	if err != nil {
		t.Fatal(err)
	}
	layer, ok := got.(overlay)
	if !ok {
		t.Fatalf("got %T, want overlay", got)
	}
	if _, nested := layer.FS.(overlay); nested {
		t.Error("Fill added a second overlay layer")
	}
	if len(layer.files) != 2 {
		t.Errorf("the overlay holds %d files, want 2", len(layer.files))
	}
}
