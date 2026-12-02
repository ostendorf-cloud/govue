// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package operator_test

import (
	"encoding/json"
	"errors"
	"html"
	"io/fs"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/govue/operator"
)

const placeholder = "__SITE_OPERATOR__"

// page is a template with the placeholder in a double quoted attribute, like
// the meta tag a site carries.
const page = `<!doctype html><head><meta name="site-operator" content="` + placeholder + `"></head><body>text</body>`

// hostile is an operator whose values hold markup, quotes and ampersands, all
// of which pass the validation rules.
func hostile() operator.Operator {
	o := validOperator()
	o.Name = `<script>alert("x")</script> & O'Brien "Co" &amp; &#34;`
	o.Street = `a" onload="alert(1)`
	o.City = `<b>City</b>&lt;`
	o.Country = "'single' & \"double\""
	return o
}

var entity = regexp.MustCompile(`&(#[0-9]+|amp|lt|gt|quot);`)

// attributeOf returns the content of the one tag attribute of the page and
// fails when the quoting of the document broke.
func attributeOf(t *testing.T, doc string) string {
	t.Helper()

	prefix := `<head><meta name="site-operator" content="`
	suffix := `"></head><body>text</body>`
	_, rest, ok := strings.Cut(doc, prefix)
	if !ok || !strings.HasSuffix(rest, suffix) {
		t.Fatalf("the document is no longer well formed: %q", doc)
	}
	attr := strings.TrimSuffix(rest, suffix)
	if strings.ContainsAny(attr, `"<>`) {
		t.Fatalf("the attribute value holds a raw quote or a bracket: %q", attr)
	}
	return attr
}

func TestOperator_AttributeValue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input operator.Operator
	}{
		{name: "plain", input: validOperator()},
		{name: "markup quotes and ampersands", input: hostile()},
		{name: "unicode", input: func() operator.Operator { o := validOperator(); o.Name = "Müller & Söhne 日本"; return o }()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.input.AttributeValue()
			if err != nil {
				t.Fatalf("AttributeValue: %v", err)
			}
			for _, bad := range []string{`"`, "<", ">", "'"} {
				if strings.Contains(got, bad) {
					t.Errorf("value holds a raw %q: %s", bad, got)
				}
			}
			if strings.Contains(entity.ReplaceAllString(got, ""), "&") {
				t.Errorf("value holds an ampersand that starts no entity: %s", got)
			}

			// What a browser reads from the attribute is the JSON of the operator.
			var back operator.Operator
			if err := json.Unmarshal([]byte(html.UnescapeString(got)), &back); err != nil {
				t.Fatalf("the attribute is no JSON: %v", err)
			}
			if back != tt.input {
				t.Errorf("round trip changed the operator")
			}
		})
	}
}

func TestOperator_AttributeValue_exact(t *testing.T) {
	t.Parallel()

	o := validOperator()
	o.Name = `A "B" & C`
	got, err := o.AttributeValue()
	if err != nil {
		t.Fatalf("AttributeValue: %v", err)
	}
	// JSON writes & as & and escapes the inner quotes with a backslash,
	// and html.EscapeString turns every quote into &#34;.
	want := `&#34;name&#34;:&#34;A \&#34;B\&#34; ` + `\` + `u0026 C&#34;`
	if !strings.Contains(got, want) {
		t.Errorf("value = %s, want it to hold %s", got, want)
	}
}

func TestOperator_AttributeValue_invalid(t *testing.T) {
	t.Parallel()

	_, err := (operator.Operator{}).AttributeValue()
	if !errors.Is(err, operator.ErrRequired) {
		t.Fatalf("err = %v, want ErrRequired", err)
	}
}

func TestOperator_Inject(t *testing.T) {
	t.Parallel()

	build := fstest.MapFS{
		"index.html":    {Data: []byte(page)},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
	o := hostile()

	got, err := o.Inject(build, placeholder)
	if err != nil {
		t.Fatalf("Inject: %v", err)
	}

	raw, err := fs.ReadFile(got, "index.html")
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	doc := string(raw)
	if strings.Contains(doc, placeholder) {
		t.Errorf("the placeholder is still there")
	}
	for _, bad := range []string{"<script>", "<b>", "onload=\"alert"} {
		if strings.Contains(doc, bad) {
			t.Errorf("the document holds the raw %q", bad)
		}
	}
	// Markup, quotes and ampersands stay inside the attribute.
	var back operator.Operator
	if err := json.Unmarshal([]byte(html.UnescapeString(attributeOf(t, doc))), &back); err != nil {
		t.Fatalf("the attribute is no JSON: %v", err)
	}
	if back != o {
		t.Errorf("round trip changed the operator")
	}

	// Every other file comes from the build.
	asset, err := fs.ReadFile(got, "assets/app.js")
	if err != nil || string(asset) != "console.log(1)" {
		t.Errorf("asset = %q, %v", asset, err)
	}
	info, err := fs.Stat(got, "index.html")
	if err != nil || info.Name() != "index.html" || info.Size() != int64(len(raw)) || info.IsDir() {
		t.Errorf("stat = %v, %v", info, err)
	}
	if _, err := fs.ReadFile(got, "missing.html"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("err = %v, want fs.ErrNotExist", err)
	}

	// The build is not changed.
	if orig, _ := fs.ReadFile(build, "index.html"); string(orig) != page {
		t.Errorf("Inject changed the build it was given")
	}
}

func TestOperator_Inject_namedFiles(t *testing.T) {
	t.Parallel()

	build := fstest.MapFS{
		"de/imprint.html": {Data: []byte(page + page)},
		"en/imprint.html": {Data: []byte(page)},
		"index.html":      {Data: []byte("no placeholder here")},
	}

	got, err := validOperator().Inject(build, placeholder, "de/imprint.html", "en/imprint.html")
	if err != nil {
		t.Fatalf("Inject: %v", err)
	}
	for _, name := range []string{"de/imprint.html", "en/imprint.html"} {
		raw, err := fs.ReadFile(got, name)
		if err != nil || strings.Contains(string(raw), placeholder) {
			t.Errorf("%s = %q, %v", name, raw, err)
		}
	}
	// Both occurrences of the first file are replaced.
	raw, _ := fs.ReadFile(got, "de/imprint.html")
	if n := strings.Count(string(raw), "Example Operator"); n != 2 {
		t.Errorf("replaced %d times, want 2", n)
	}
	if raw, _ := fs.ReadFile(got, "index.html"); string(raw) != "no placeholder here" {
		t.Errorf("a file that was not named changed")
	}
}

func TestOperator_Inject_refused(t *testing.T) {
	t.Parallel()

	secret := "hunter2-not-an-address"
	bad := validOperator()
	bad.Email = secret

	tests := []struct {
		name        string
		operator    operator.Operator
		build       fs.FS
		placeholder string
		files       []string
		want        error
	}{
		{name: "invalid operator", operator: bad, build: fstest.MapFS{"index.html": {Data: []byte(page)}}, placeholder: placeholder, want: operator.ErrInvalidEmail},
		{name: "zero operator", operator: operator.Operator{}, build: fstest.MapFS{"index.html": {Data: []byte(page)}}, placeholder: placeholder, want: operator.ErrRequired},
		{name: "build without index.html", operator: validOperator(), build: fstest.MapFS{}, placeholder: placeholder, want: fs.ErrNotExist},
		{name: "named file is missing", operator: validOperator(), build: fstest.MapFS{"index.html": {Data: []byte(page)}}, placeholder: placeholder, files: []string{"en/imprint.html"}, want: fs.ErrNotExist},
		{name: "file without the placeholder", operator: validOperator(), build: fstest.MapFS{"index.html": {Data: []byte("<html></html>")}}, placeholder: placeholder},
		{name: "second file without the placeholder", operator: validOperator(), build: fstest.MapFS{"index.html": {Data: []byte(page)}, "b.html": {Data: []byte("x")}}, placeholder: placeholder, files: []string{"index.html", "b.html"}},
		{name: "empty placeholder", operator: validOperator(), build: fstest.MapFS{"index.html": {Data: []byte(page)}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.operator.Inject(tt.build, tt.placeholder, tt.files...)
			if err == nil {
				t.Fatal("want an error")
			}
			if got != nil {
				t.Errorf("a refused build must not be returned")
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			for _, value := range []string{secret, "Example Operator", "operator@example.com"} {
				if strings.Contains(err.Error(), value) {
					t.Errorf("error quotes a value: %v", err)
				}
			}
		})
	}
}
