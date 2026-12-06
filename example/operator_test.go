// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"html"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/govue/logging"
	"github.com/ostendorf-cloud/govue/operator"
)

// updateGolden rewrites the filled operator blocks in web/example/testdata.
var updateGolden = flag.Bool("update", false, "rewrite the golden files of the operator block")

// webTestdata is the testdata directory of web/example, shared with Vitest.
const webTestdata = "../web/example/testdata"

// operatorBuild is a frontend build whose imprint and privacy pages carry the
// placeholder of the operator and the block with the tokens of operator.Fill.
func operatorBuild(t *testing.T) string {
	t.Helper()
	return operatorBuildWith(t, func(string) string { return `<p>__GOVUE_OPERATOR_NAME__</p>` })
}

// operatorBuildWith writes the pages with block(lang) as the operator block.
func operatorBuildWith(t *testing.T, block func(lang string) string) string {
	t.Helper()
	dir := writeFrontendBuild(t)
	for _, file := range operatorFiles() {
		lang := strings.SplitN(file, "/", 2)[0]
		page := `<!doctype html><html lang="` + lang +
			`"><head><title>t</title><meta name="operator" content="` + operatorPlaceholder +
			`"></head><body><main>` + block(lang) + `</main><p>page:` + file +
			`</p><script type="module" src="/assets/index-BXa3k2_9.js"></script></body></html>`
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(file)), []byte(page), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// fixtureOperator is web/example/testdata/operator.json, the operator the
// Vitest test renders in the browser.
func fixtureOperator(t *testing.T) operator.Operator {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(webTestdata, "operator.json"))
	if err != nil {
		t.Fatal(err)
	}
	var o operator.Operator
	if err := json.Unmarshal(raw, &o); err != nil {
		t.Fatal(err)
	}
	if err := o.Validate(); err != nil {
		t.Fatalf("the fixture operator is invalid: %v", err)
	}
	return o
}

// blockTag cuts the operator block out of a served page.
var blockTag = regexp.MustCompile(`(?s)<address data-operator[^>]*>.*?</address>`)

// tagText is the text of markup as a visitor without JavaScript reads it.
var tagText = regexp.MustCompile(`<[^>]*>`)

// TestFrontendFillsTheOperator serves the operator block the prerender of
// web/example writes, with the tokens of operator.Fill, and reads it back
// without running a script. operatorBlock.test.ts in web/example renders the
// same block in the browser and compares it with the golden file written here.
func TestFrontendFillsTheOperator(t *testing.T) {
	op := fixtureOperator(t)
	tokens := map[string]string{}
	for _, lang := range siteLanguages {
		raw, err := os.ReadFile(filepath.Join(webTestdata, "operator-block."+lang+".tokens.golden"))
		if err != nil {
			t.Fatal(err)
		}
		tokens[lang] = strings.TrimSpace(string(raw))
	}
	cfg, err := loadFrontendConfig(operatorEnv(operatorBuildWith(t, func(lang string) string { return tokens[lang] }), nil))
	if err != nil {
		t.Fatal(err)
	}
	cfg.operator = &op
	var logs bytes.Buffer
	s, err := newFrontend(cfg, logging.New(&logs, slog.LevelDebug))
	if err != nil {
		t.Fatalf("newFrontend: %v", err)
	}
	h := s.Handler()

	for _, lang := range siteLanguages {
		for _, page := range []string{"imprint", "privacy"} {
			target := "/" + lang + "/" + page
			res := do(t, h, http.MethodGet, target, nil)
			got := bodyOf(t, res)
			if res.StatusCode != http.StatusOK {
				t.Fatalf("%s: status %d", target, res.StatusCode)
			}
			if strings.Contains(got, operatorTokenPrefix) || strings.Contains(got, operatorPlaceholder) {
				t.Errorf("%s: a token is left: %s", target, got)
			}
			block := blockTag.FindString(got)
			if block == "" {
				t.Fatalf("%s: no operator block: %s", target, got)
			}
			text := html.UnescapeString(tagText.ReplaceAllString(block, "\n"))
			for _, want := range []string{op.Name, op.Street, op.PostalCode + " " + op.City, op.Email, op.Phone} {
				if !strings.Contains(text, want) {
					t.Errorf("%s: the block does not read %q:\n%s", target, want, text)
				}
			}
			if strings.Contains(block, "<b>") {
				t.Errorf("%s: a value reached the markup: %s", target, block)
			}
			// The derived tokens: both links, and the name in the place of
			// the content responsible, which the fixture leaves empty.
			for _, want := range []string{
				`<a href="mailto:operator@example.com">`,
				`<a href="tel:+00123456">`,
				html.EscapeString(op.Name) + `</p>`,
			} {
				if !strings.Contains(block, want) {
					t.Errorf("%s: the block lacks %s:\n%s", target, want, block)
				}
			}
			// The meta path still carries the same operator.
			_, rest, _ := strings.Cut(got, `<meta name="operator" content="`)
			attr, _, _ := strings.Cut(rest, `">`)
			var back operator.Operator
			if err := json.Unmarshal([]byte(html.UnescapeString(attr)), &back); err != nil || back != op {
				t.Errorf("%s: the meta tag no longer carries the operator: %v", target, err)
			}

			// Both pages carry the same block, so one golden file per
			// language covers both.
			golden := filepath.Join(webTestdata, "operator-block."+lang+".filled.golden")
			if *updateGolden && page == "imprint" {
				if err := os.WriteFile(golden, []byte(block+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				continue
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (run go test ./example -run TestFrontendFillsTheOperator -update)", err)
			}
			if block != strings.TrimSpace(string(want)) {
				t.Errorf("%s: the filled block differs from %s:\n%s", target, golden, block)
			}
		}
	}
	if strings.Contains(logs.String(), "Example") || strings.Contains(logs.String(), "operator@") {
		t.Errorf("a log line holds an operator value: %s", logs.String())
	}
}

func TestFrontendRefusesTokensWithoutOperatorPages(t *testing.T) {
	cfg, err := loadFrontendConfig(frontendEnv(operatorBuild(t)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newFrontend(cfg, testLogger()); err == nil {
		t.Fatal("a build with raw operator tokens is served")
	}
}

func operatorEnv(siteDir string, extra map[string]string) func(string) string {
	env := map[string]string{
		"SITE_DIR":             siteDir,
		"OPERATOR_PAGES":       "true",
		operator.EnvName:       `<b>Example</b> & "Co"`,
		operator.EnvStreet:     "Example Street 1",
		operator.EnvPostalCode: "12345",
		operator.EnvCity:       "Example City",
		operator.EnvEmail:      "operator@example.com",
	}
	for k, v := range extra {
		env[k] = v
	}
	return func(key string) string { return env[key] }
}

func TestFrontendOperatorPagesAreOffByDefault(t *testing.T) {
	cfg, err := loadFrontendConfig(frontendEnv(writeFrontendBuild(t)))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.operator != nil {
		t.Error("the operator is loaded without OPERATOR_PAGES")
	}
}

func TestFrontendOperatorPagesNeedTheRequiredVariables(t *testing.T) {
	env := map[string]string{"SITE_DIR": t.TempDir(), "OPERATOR_PAGES": "true"}
	_, err := loadFrontendConfig(func(key string) string { return env[key] })
	if !errors.Is(err, operator.ErrRequired) {
		t.Fatalf("err = %v, want operator.ErrRequired", err)
	}
	for _, name := range []string{operator.EnvName, operator.EnvStreet, operator.EnvPostalCode, operator.EnvCity, operator.EnvEmail} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("the error does not name %s: %v", name, err)
		}
	}
}

func TestFrontendServesTheOperatorEscaped(t *testing.T) {
	cfg, err := loadFrontendConfig(operatorEnv(operatorBuild(t), nil))
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	s, err := newFrontend(cfg, logging.New(&logs, slog.LevelDebug))
	if err != nil {
		t.Fatalf("newFrontend: %v", err)
	}
	h := s.Handler()

	for _, target := range []string{"/de/imprint", "/en/imprint", "/de/privacy", "/en/privacy"} {
		res := do(t, h, http.MethodGet, target, nil)
		got := bodyOf(t, res)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", target, res.StatusCode)
		}
		if strings.Contains(got, operatorPlaceholder) || strings.Contains(got, "<b>Example") {
			t.Errorf("%s: the placeholder is left or the markup is raw: %s", target, got)
		}
		_, rest, ok := strings.Cut(got, `<meta name="operator" content="`)
		if !ok {
			t.Fatalf("%s: no operator tag: %s", target, got)
		}
		attr, _, ok := strings.Cut(rest, `">`)
		if !ok || strings.ContainsAny(attr, `"<>`) {
			t.Fatalf("%s: the attribute is not well formed: %q", target, attr)
		}
		var back operator.Operator
		if err := json.Unmarshal([]byte(html.UnescapeString(attr)), &back); err != nil {
			t.Fatalf("%s: the attribute is no JSON: %v", target, err)
		}
		if back != *cfg.operator {
			t.Errorf("%s: the operator changed on the way", target)
		}
	}
	// A page that is no legal page carries no operator.
	if got := bodyOf(t, do(t, h, http.MethodGet, "/de/", nil)); strings.Contains(got, "operator") {
		t.Errorf("the home page carries the operator: %s", got)
	}
	if strings.Contains(logs.String(), "Example") || strings.Contains(logs.String(), "operator@") {
		t.Errorf("a log line holds an operator value: %s", logs.String())
	}
}

func TestFrontendRefusesABuildWithoutThePlaceholder(t *testing.T) {
	cfg, err := loadFrontendConfig(operatorEnv(writeFrontendBuild(t), nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newFrontend(cfg, testLogger()); err == nil {
		t.Fatal("a build without the placeholder is served")
	} else if strings.Contains(err.Error(), "Example") {
		t.Errorf("the error quotes a value: %v", err)
	}
}
