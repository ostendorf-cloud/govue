// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package operator_test

import (
	"encoding/json"
	"errors"
	"html"
	"io/fs"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"unicode"

	"github.com/ostendorf-cloud/govue/operator"
)

// fillPage is an imprint block with every required token and the line of the
// phone.
const fillPage = `<!doctype html><html><head><title>t</title></head><body><address>` +
	`<p>__GOVUE_OPERATOR_NAME__</p>` +
	`<p>__GOVUE_OPERATOR_STREET__</p>` +
	`<p>__GOVUE_OPERATOR_POSTAL_CODE__ __GOVUE_OPERATOR_CITY__</p>` +
	`<p>__GOVUE_OPERATOR_EMAIL__</p>` +
	`__GOVUE_OPERATOR_BEGIN_PHONE__<p>Phone: __GOVUE_OPERATOR_PHONE__</p>__GOVUE_OPERATOR_END_PHONE__` +
	`</address></body></html>`

// fillOne runs Fill on one page and returns the filled text.
func fillOne(t *testing.T, o operator.Operator, page string) string {
	t.Helper()

	got, err := o.Fill(fstest.MapFS{"index.html": {Data: []byte(page)}})
	if err != nil {
		t.Fatalf("Fill: %v", err)
	}
	raw, err := fs.ReadFile(got, "index.html")
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	return string(raw)
}

func TestOperator_Fill(t *testing.T) {
	t.Parallel()

	withPhone := validOperator()
	withPhone.Phone = "+49 123 456"

	tests := []struct {
		name  string
		input operator.Operator
		want  string
	}{
		{
			name:  "optional line removed",
			input: validOperator(),
			want: `<!doctype html><html><head><title>t</title></head><body><address>` +
				`<p>Example Operator</p><p>Example Street 1</p><p>12345 Example City</p>` +
				`<p>operator@example.com</p></address></body></html>`,
		},
		{
			name:  "optional line kept",
			input: withPhone,
			want: `<!doctype html><html><head><title>t</title></head><body><address>` +
				`<p>Example Operator</p><p>Example Street 1</p><p>12345 Example City</p>` +
				`<p>operator@example.com</p><p>Phone: +49 123 456</p></address></body></html>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := fillOne(t, tt.input, fillPage); got != tt.want {
				t.Errorf("Fill =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

func TestOperator_Fill_escapes(t *testing.T) {
	t.Parallel()

	o := hostile()
	got := fillOne(t, o, fillPage)

	for _, bad := range []string{"<script>", "<b>", `a" onload`, "O'Brien"} {
		if strings.Contains(got, bad) {
			t.Errorf("the document holds the raw %q: %s", bad, got)
		}
	}
	// Every ampersand starts an entity, so none of them changes the markup.
	if strings.Contains(entity.ReplaceAllString(got, ""), "&") {
		t.Errorf("an ampersand starts no entity: %s", got)
	}
	// The markup around the values is unchanged, and the text a browser reads
	// is the value itself.
	_, rest, ok := strings.Cut(got, "<address><p>")
	if !ok {
		t.Fatalf("the block is gone: %s", got)
	}
	name, _, ok := strings.Cut(rest, "</p><p>")
	if !ok {
		t.Fatalf("the block is no longer well formed: %s", got)
	}
	if html.UnescapeString(name) != o.Name {
		t.Errorf("the name reads back as %q", html.UnescapeString(name))
	}
	if strings.Count(got, "<p>") != 4 || strings.Count(got, "</p>") != 4 {
		t.Errorf("the number of elements changed: %s", got)
	}
}

// TestOperator_Fill_valueWithTokenText refuses a value that holds the token
// prefix, alone and in either order with Inject, because Inject writes the
// value into the meta tag of the page Fill scans. The error names the
// variable and quotes no part of the value.
func TestOperator_Fill_valueWithTokenText(t *testing.T) {
	t.Parallel()

	both := `<!doctype html><head><meta name="site-operator" content="` + placeholder + `"></head><body>` +
		`<p>__GOVUE_OPERATOR_NAME__</p>` +
		`__GOVUE_OPERATOR_BEGIN_PHONE__<p>__GOVUE_OPERATOR_PHONE__</p>__GOVUE_OPERATOR_END_PHONE__</body>`

	withName := func(v string) operator.Operator {
		o := validOperator()
		o.Name = v
		return o
	}
	withPhone := func(v string) operator.Operator {
		o := validOperator()
		o.Phone = v
		return o
	}
	tests := []struct {
		name     string
		operator operator.Operator
		variable string
		parts    []string
	}{
		{name: "known token", operator: withName("Acme __GOVUE_OPERATOR_EMAIL__ Ltd"), variable: operator.EnvName, parts: []string{"Acme", "EMAIL__", "Ltd"}},
		{name: "unknown token", operator: withName("Acme __GOVUE_OPERATOR_FAX__ Ltd"), variable: operator.EnvName, parts: []string{"Acme", "FAX", "Ltd"}},
		{name: "bare prefix", operator: withName("Acme__GOVUE_OPERATOR_"), variable: operator.EnvName, parts: []string{"Acme"}},
		{name: "optional field", operator: withPhone("555 __GOVUE_OPERATOR_BEGIN_PHONE__"), variable: operator.EnvPhone, parts: []string{"555", "BEGIN_PHONE"}},
	}

	for _, tt := range tests {
		o := tt.operator
		orders := []struct {
			name string
			run  func(*testing.T, fs.FS) (fs.FS, error)
		}{
			{name: "fill", run: func(_ *testing.T, b fs.FS) (fs.FS, error) { return o.Fill(b) }},
			{name: "fill then inject", run: func(_ *testing.T, b fs.FS) (fs.FS, error) {
				b, err := o.Fill(b)
				if err != nil {
					return nil, err
				}
				return o.Inject(b, placeholder)
			}},
			{name: "inject then fill", run: func(t *testing.T, b fs.FS) (fs.FS, error) {
				b, err := o.Inject(b, placeholder)
				if err != nil {
					t.Fatalf("Inject: %v", err)
				}
				return o.Fill(b)
			}},
		}
		for _, order := range orders {
			t.Run(tt.name+"/"+order.name, func(t *testing.T) {
				t.Parallel()

				got, err := order.run(t, fstest.MapFS{"index.html": {Data: []byte(both)}})
				if err == nil {
					t.Fatal("want an error")
				}
				if got != nil {
					t.Errorf("a refused build must not be returned")
				}
				if !strings.Contains(err.Error(), tt.variable) {
					t.Errorf("error does not name %s: %v", tt.variable, err)
				}
				for _, part := range tt.parts {
					if strings.Contains(err.Error(), part) {
						t.Errorf("error quotes a part of the value: %v", err)
					}
				}
			})
		}
	}
}

// TestOperator_Inject_valueWithTokenText keeps Inject as it is: the rule of
// Fill does not refuse such a value for the meta tag alone.
func TestOperator_Inject_valueWithTokenText(t *testing.T) {
	t.Parallel()

	o := validOperator()
	o.Name = "Acme __GOVUE_OPERATOR_EMAIL__ Ltd"
	if _, err := o.Inject(fstest.MapFS{"index.html": {Data: []byte(page)}}, placeholder); err != nil {
		t.Errorf("Inject: %v", err)
	}
}

func TestOperator_Fill_everyField(t *testing.T) {
	t.Parallel()

	// The token names follow the JSON names of Operator, so a new field without
	// a token fails here.
	o := validOperator()
	o.Country = "Country X"
	o.Phone = "Phone X"
	o.Representative = "Representative X"
	o.Register = "Register X"
	o.VATID = "VAT X"
	o.ContentResponsible = "Content X"
	o.DataProtection = "Protection X"

	var encoded map[string]string
	raw, _ := json.Marshal(o)
	if err := json.Unmarshal(raw, &encoded); err != nil {
		t.Fatal(err)
	}
	typ := reflect.TypeFor[operator.Operator]()
	if len(encoded) != typ.NumField() {
		t.Fatalf("%d JSON names for %d fields", len(encoded), typ.NumField())
	}
	for jsonName, value := range encoded {
		token := "__GOVUE_OPERATOR_" + upperSnake(jsonName) + "__"
		if got := fillOne(t, o, "<p>"+token+"</p>"); got != "<p>"+value+"</p>" {
			t.Errorf("%s: Fill = %s, want %s", token, got, value)
		}
	}
}

// upperSnake turns a JSON name such as vatId into VAT_ID.
func upperSnake(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) && i > 0 {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToUpper(r))
	}
	return b.String()
}

func TestOperator_Fill_namedFiles(t *testing.T) {
	t.Parallel()

	build := fstest.MapFS{
		"de/imprint/index.html": {Data: []byte(fillPage)},
		"en/imprint/index.html": {Data: []byte(fillPage)},
		"index.html":            {Data: []byte("no token here")},
		"assets/app.js":         {Data: []byte("console.log(1)")},
	}
	got, err := validOperator().Fill(build, "de/imprint/index.html", "en/imprint/index.html")
	if err != nil {
		t.Fatalf("Fill: %v", err)
	}
	for _, name := range []string{"de/imprint/index.html", "en/imprint/index.html"} {
		raw, err := fs.ReadFile(got, name)
		if err != nil || strings.Contains(string(raw), "__GOVUE_OPERATOR_") || !strings.Contains(string(raw), "Example Operator") {
			t.Errorf("%s = %q, %v", name, raw, err)
		}
		info, err := fs.Stat(got, name)
		if err != nil || info.Size() != int64(len(raw)) || info.Name() != "index.html" {
			t.Errorf("stat %s = %v, %v", name, info, err)
		}
	}
	if raw, _ := fs.ReadFile(got, "index.html"); string(raw) != "no token here" {
		t.Errorf("a file that was not named changed")
	}
	if raw, _ := fs.ReadFile(got, "assets/app.js"); string(raw) != "console.log(1)" {
		t.Errorf("an asset changed")
	}
	if orig, _ := fs.ReadFile(build, "de/imprint/index.html"); string(orig) != fillPage {
		t.Errorf("Fill changed the build it was given")
	}
}

func TestOperator_Fill_refused(t *testing.T) {
	t.Parallel()

	secret := "hunter2-not-an-address"
	bad := validOperator()
	bad.Email = secret
	// A set phone and a register put values into the page before the refusal.
	full := validOperator()
	full.Phone = "+49 555 0100"
	full.Register = "Register Court 42"

	tests := []struct {
		name     string
		operator operator.Operator
		page     string
		files    []string
		want     error
	}{
		{name: "invalid operator", operator: bad, page: fillPage, want: operator.ErrInvalidEmail},
		{name: "zero operator", operator: operator.Operator{}, page: fillPage, want: operator.ErrRequired},
		{name: "missing file", operator: full, page: fillPage, files: []string{"en/imprint/index.html"}, want: fs.ErrNotExist},
		{name: "no token", operator: full, page: "<p>Example Operator</p>"},
		{name: "unknown field", operator: full, page: "<p>__GOVUE_OPERATOR_NAME__ __GOVUE_OPERATOR_FAX__</p>"},
		{name: "lower case token", operator: full, page: "<p>__GOVUE_OPERATOR_name__</p>"},
		{name: "unclosed token", operator: full, page: "<p>__GOVUE_OPERATOR_NAME</p>"},
		{name: "empty token", operator: full, page: "<p>__GOVUE_OPERATOR___</p>"},
		{name: "begin without end", operator: full, page: "__GOVUE_OPERATOR_BEGIN_PHONE__<p>__GOVUE_OPERATOR_PHONE__</p>"},
		{name: "end without begin", operator: full, page: "<p>__GOVUE_OPERATOR_PHONE__</p>__GOVUE_OPERATOR_END_PHONE__"},
		{name: "end of another line", operator: full, page: "__GOVUE_OPERATOR_BEGIN_PHONE__x__GOVUE_OPERATOR_END_REGISTER__"},
		{name: "nested lines", operator: full, page: "__GOVUE_OPERATOR_BEGIN_PHONE__a__GOVUE_OPERATOR_BEGIN_REGISTER__b__GOVUE_OPERATOR_END_REGISTER____GOVUE_OPERATOR_END_PHONE__"},
		{name: "line of a required field", operator: full, page: "__GOVUE_OPERATOR_BEGIN_NAME__x__GOVUE_OPERATOR_END_NAME__"},
		{name: "line of an unknown field", operator: full, page: "__GOVUE_OPERATOR_BEGIN_FAX__x__GOVUE_OPERATOR_END_FAX__"},
		{name: "second file refused", operator: full, page: fillPage, files: []string{"index.html", "b.html"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			build := fstest.MapFS{
				"index.html": {Data: []byte(tt.page)},
				"b.html":     {Data: []byte("<p>no token</p>")},
			}
			got, err := tt.operator.Fill(build, tt.files...)
			if err == nil {
				t.Fatal("want an error")
			}
			if got != nil {
				t.Errorf("a refused build must not be returned")
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			for _, value := range []string{secret, "Example Operator", "Example Street", "12345", "Example City", "operator@example.com", "+49 555", "Register Court"} {
				if strings.Contains(err.Error(), value) {
					t.Errorf("error quotes a value: %v", err)
				}
			}
		})
	}
}

// TestOperator_FillAndInject runs both on one file in either order: the
// meta tag carries the same JSON as with Inject alone, and the text carries
// the filled values.
func TestOperator_FillAndInject(t *testing.T) {
	t.Parallel()

	both := `<!doctype html><head><meta name="site-operator" content="` + placeholder + `"></head><body>` +
		`<p>__GOVUE_OPERATOR_NAME__</p></body>`
	o := hostile()

	injectOnly, err := o.Inject(fstest.MapFS{"index.html": {Data: []byte(both)}}, placeholder)
	if err != nil {
		t.Fatalf("Inject: %v", err)
	}
	injectOnlyRaw, _ := fs.ReadFile(injectOnly, "index.html")
	wantMeta, _, _ := strings.Cut(string(injectOnlyRaw), "<body>")

	orders := []struct {
		name string
		run  func(fs.FS) (fs.FS, error)
	}{
		{name: "fill then inject", run: func(b fs.FS) (fs.FS, error) {
			b, err := o.Fill(b)
			if err != nil {
				return nil, err
			}
			return o.Inject(b, placeholder)
		}},
		{name: "inject then fill", run: func(b fs.FS) (fs.FS, error) {
			b, err := o.Inject(b, placeholder)
			if err != nil {
				return nil, err
			}
			return o.Fill(b)
		}},
	}
	for _, tt := range orders {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			build := fstest.MapFS{
				"index.html":    {Data: []byte(both)},
				"assets/app.js": {Data: []byte("console.log(1)")},
			}
			got, err := tt.run(build)
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			raw, err := fs.ReadFile(got, "index.html")
			if err != nil {
				t.Fatal(err)
			}
			head, body, ok := strings.Cut(string(raw), "<body>")
			if !ok {
				t.Fatalf("no body: %s", raw)
			}
			if head != wantMeta {
				t.Errorf("the meta path changed:\n%s\nwant\n%s", head, wantMeta)
			}
			var back operator.Operator
			if err := json.Unmarshal([]byte(html.UnescapeString(attributeOf(t, head+"<body>text</body>"))), &back); err != nil {
				t.Fatalf("the attribute is no JSON: %v", err)
			}
			if back != o {
				t.Errorf("round trip changed the operator")
			}
			if want := "<p>" + html.EscapeString(o.Name) + "</p></body>"; body != want {
				t.Errorf("body = %s, want %s", body, want)
			}
			if asset, err := fs.ReadFile(got, "assets/app.js"); err != nil || string(asset) != "console.log(1)" {
				t.Errorf("asset = %q, %v", asset, err)
			}
		})
	}
}
