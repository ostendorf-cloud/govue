// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package frontend_test

import (
	"errors"
	stdhtml "html"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/govue/frontend"
)

// metaPage is a shell with a head, like the index.html of a Vite build.
const metaPage = `<!doctype html><html><head><meta charset="UTF-8"><title>t</title></head><body><div id="app"></div></body></html>`

func metaBuild() fstest.MapFS {
	return fstest.MapFS{
		"index.html":    {Data: []byte(metaPage)},
		"other.html":    {Data: []byte(metaPage)},
		"assets/app.js": {Data: []byte("console.log(1)")},
	}
}

func readFile(t *testing.T, fsys fs.FS, name string) string {
	t.Helper()
	raw, err := fs.ReadFile(fsys, name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(raw)
}

// attribute returns the content of the first meta tag called name, undone
// the way a browser undoes it, and fails when the quoting broke.
func attribute(t *testing.T, doc, name string) string {
	t.Helper()
	opening := `<meta name="` + name + `" content="`
	_, rest, ok := strings.Cut(doc, opening)
	if !ok {
		t.Fatalf("no meta tag %q in %q", name, doc)
	}
	value, tail, ok := strings.Cut(rest, `">`)
	if !ok || strings.ContainsAny(value, `"<>`) {
		t.Fatalf("the attribute is not closed cleanly: %q", rest)
	}
	if !strings.HasPrefix(doc, "<!doctype html><html><head>"+opening) {
		t.Errorf("the tag does not sit right after the head tag: %q", doc)
	}
	if !strings.HasSuffix(doc, tail) || !strings.Contains(tail, "<meta charset") {
		t.Errorf("the rest of the page changed: %q", tail)
	}
	return stdhtml.UnescapeString(value)
}

func TestInjectMeta(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		value string
	}{
		{name: "plain", value: "3f2a9c1e-7b64-4d0a-9e55-0c1d2e3f4a5b"},
		{name: "markup", value: `<script>alert("x")</script>`},
		{name: "attribute break out", value: `a" onload="alert(1)`},
		{name: "ampersands and entities", value: `a&b &amp; &#34; &lt;`},
		{name: "single quotes", value: `O'Brien 'x'`},
		{name: "unicode", value: "Müller 日本"},
		{name: "a space", value: " "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			build := metaBuild()
			got, err := frontend.InjectMeta(build, "analytics-id", tt.value)
			if err != nil {
				t.Fatalf("InjectMeta: %v", err)
			}
			doc := readFile(t, got, "index.html")
			if back := attribute(t, doc, "analytics-id"); back != tt.value {
				t.Errorf("round trip = %q, want %q", back, tt.value)
			}
			if strings.Count(doc, "<meta name=") != 1 {
				t.Errorf("want exactly one injected tag: %q", doc)
			}
			// Every other file comes from the build, and the build itself is untouched.
			if js := readFile(t, got, "assets/app.js"); js != "console.log(1)" {
				t.Errorf("asset = %q", js)
			}
			if other := readFile(t, got, "other.html"); other != metaPage {
				t.Errorf("a file that was not named changed: %q", other)
			}
			if orig := readFile(t, build, "index.html"); orig != metaPage {
				t.Errorf("InjectMeta changed the build it was given")
			}
			info, err := fs.Stat(got, "index.html")
			if err != nil || info.Size() != int64(len(doc)) || info.IsDir() {
				t.Errorf("stat = %v, %v", info, err)
			}
		})
	}
}

func TestInjectMeta_hostileValueStaysInTheAttribute(t *testing.T) {
	t.Parallel()
	got, err := frontend.InjectMeta(metaBuild(), "site", `"><script>alert(1)</script><meta x="`)
	if err != nil {
		t.Fatalf("InjectMeta: %v", err)
	}
	doc := readFile(t, got, "index.html")
	for _, bad := range []string{"<script>", "<meta x="} {
		if strings.Contains(doc, bad) {
			t.Errorf("the page holds the raw %q: %q", bad, doc)
		}
	}
	if strings.Count(doc, "<meta ") != 2 {
		t.Errorf("want the injected tag and the charset tag only: %q", doc)
	}
}

func TestInjectMeta_emptyValue(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		build fs.FS
		files []string
	}{
		{name: "default file", build: metaBuild()},
		{name: "named file", build: metaBuild(), files: []string{"other.html"}},
		// Nothing is injected, so nothing is read, and a build with no index
		// is no error for a value the deployment left out.
		{name: "no file to read", build: fstest.MapFS{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := frontend.InjectMeta(tt.build, "analytics-id", "", tt.files...)
			if err != nil {
				t.Fatalf("InjectMeta: %v", err)
			}
			if got == nil {
				t.Fatalf("an empty value returned no build")
			}
			for _, name := range []string{"index.html", "other.html"} {
				if _, err := fs.Stat(tt.build, name); err != nil {
					continue
				}
				if doc := readFile(t, got, name); doc != metaPage {
					t.Errorf("an empty value changed %s: %q", name, doc)
				}
			}
		})
	}
}

func TestInjectMeta_namedFiles(t *testing.T) {
	t.Parallel()
	got, err := frontend.InjectMeta(metaBuild(), "site", "x", "other.html", "other.html")
	if err != nil {
		t.Fatalf("InjectMeta: %v", err)
	}
	if doc := readFile(t, got, "other.html"); strings.Count(doc, "<meta name=") != 1 {
		t.Errorf("a file named twice must carry one tag: %q", doc)
	}
	if doc := readFile(t, got, "index.html"); doc != metaPage {
		t.Errorf("the default file changed although another was named: %q", doc)
	}
}

func TestInjectMeta_repeated(t *testing.T) {
	t.Parallel()

	t.Run("same name twice", func(t *testing.T) {
		t.Parallel()
		once, err := frontend.InjectMeta(metaBuild(), "site", "one")
		if err != nil {
			t.Fatalf("first call: %v", err)
		}
		_, err = frontend.InjectMeta(once, "site", "two")
		if !errors.Is(err, frontend.ErrMetaDuplicate) {
			t.Fatalf("second call: err = %v, want ErrMetaDuplicate", err)
		}
		if doc := readFile(t, once, "index.html"); strings.Count(doc, `name="site"`) != 1 || strings.Contains(doc, "two") {
			t.Errorf("the refused call changed the page: %q", doc)
		}
	})

	t.Run("another name", func(t *testing.T) {
		t.Parallel()
		once, err := frontend.InjectMeta(metaBuild(), "site", "one")
		if err != nil {
			t.Fatalf("first call: %v", err)
		}
		twice, err := frontend.InjectMeta(once, "other", "two")
		if err != nil {
			t.Fatalf("second call: %v", err)
		}
		doc := readFile(t, twice, "index.html")
		for name, want := range map[string]string{"site": "one", "other": "two"} {
			if !strings.Contains(doc, `<meta name="`+name+`" content="`+want+`">`) {
				t.Errorf("tag %s=%s missing: %q", name, want, doc)
			}
		}
	})

	t.Run("same input twice", func(t *testing.T) {
		t.Parallel()
		// Two calls on the same build give the same page: nothing is kept
		// between calls.
		a, err := frontend.InjectMeta(metaBuild(), "site", "one")
		if err != nil {
			t.Fatalf("a: %v", err)
		}
		b, err := frontend.InjectMeta(metaBuild(), "site", "one")
		if err != nil {
			t.Fatalf("b: %v", err)
		}
		if readFile(t, a, "index.html") != readFile(t, b, "index.html") {
			t.Errorf("two calls on the same input differ")
		}
	})
}

func TestInjectMeta_refuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		build fs.FS
		meta  string
		value string
		files []string
		want  error
	}{
		{name: "empty name", build: metaBuild(), meta: "", value: "x", want: frontend.ErrMetaName},
		{name: "empty name and empty value", build: metaBuild(), meta: "", value: "", want: frontend.ErrMetaName},
		{name: "name with a quote", build: metaBuild(), meta: `a"b`, value: "x", want: frontend.ErrMetaName},
		{name: "name with a space", build: metaBuild(), meta: "a b", value: "x", want: frontend.ErrMetaName},
		{name: "name with a bracket", build: metaBuild(), meta: "a>b", value: "x", want: frontend.ErrMetaName},
		{name: "name too long", build: metaBuild(), meta: strings.Repeat("a", 65), value: "x", want: frontend.ErrMetaName},
		{name: "invalid UTF-8", build: metaBuild(), meta: "site", value: "a\xffb", want: frontend.ErrMetaValue},
		{name: "newline", build: metaBuild(), meta: "site", value: "a\nb", want: frontend.ErrMetaValue},
		{name: "NUL", build: metaBuild(), meta: "site", value: "a\x00b", want: frontend.ErrMetaValue},
		{name: "tab", build: metaBuild(), meta: "site", value: "a\tb", want: frontend.ErrMetaValue},
		{name: "missing file", build: fstest.MapFS{}, meta: "site", value: "x", want: fs.ErrNotExist},
		{
			name: "missing named file", build: metaBuild(), meta: "site", value: "x",
			files: []string{"nope.html"}, want: fs.ErrNotExist,
		},
		{
			name: "no head", build: fstest.MapFS{"index.html": {Data: []byte(`<html><body></body></html>`)}},
			meta: "site", value: "x", want: frontend.ErrMetaNoHead,
		},
		{
			name: "header element only", build: fstest.MapFS{"index.html": {Data: []byte(`<html><header>x</header></html>`)}},
			meta: "site", value: "x", want: frontend.ErrMetaNoHead,
		},
		{
			name: "head only in a comment", build: fstest.MapFS{"index.html": {Data: []byte(`<!-- <head> --><body></body>`)}},
			meta: "site", value: "x", want: frontend.ErrMetaNoHead,
		},
		{
			name: "the tag is already there", meta: "site", value: "x", want: frontend.ErrMetaDuplicate,
			build: fstest.MapFS{"index.html": {Data: []byte(`<head><meta name="site" content="old"></head>`)}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := frontend.InjectMeta(tt.build, tt.meta, tt.value, tt.files...)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if got != nil {
				t.Errorf("a refusal returned a build")
			}
		})
	}
}

// The value never reaches an error, not even one of the file system.
func TestInjectMeta_errorNeverQuotesTheValue(t *testing.T) {
	t.Parallel()
	const secret = "visible-in-no-error"
	for _, build := range []fs.FS{
		fstest.MapFS{},
		fstest.MapFS{"index.html": {Data: []byte("no head")}},
		fstest.MapFS{"index.html": {Data: []byte(`<head><meta name="site" content="x">`)}},
	} {
		_, err := frontend.InjectMeta(build, "site", secret)
		if err == nil {
			t.Fatalf("want a refusal")
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error quotes the value: %v", err)
		}
	}
}

// The helper is meant for Config.Build: the served shell carries the tag, in
// app mode with the favicon links and the boot script around it.
func TestInjectMeta_servedInAppMode(t *testing.T) {
	t.Parallel()
	build, err := frontend.InjectMeta(appBuildOf(), "analytics-website-id", `id"&<1>`)
	if err != nil {
		t.Fatalf("InjectMeta: %v", err)
	}
	cfg := appConfig(appBuildOf(), io.Discard)
	cfg.Build = build
	s, err := frontend.New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	res := do(t, s.Handler(), http.MethodGet, "/documents/42", nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", res.StatusCode)
	}
	page := body(t, res)
	want := `<meta name="analytics-website-id" content="id&#34;&amp;&lt;1&gt;">`
	if !strings.Contains(page, want) {
		t.Errorf("the served shell lacks %s:\n%s", want, page)
	}
	if strings.Contains(page, `id"&<1>`) {
		t.Errorf("the served shell holds the raw value")
	}
}
