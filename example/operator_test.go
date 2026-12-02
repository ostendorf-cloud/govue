// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"html"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/govue/logging"
	"github.com/ostendorf-cloud/govue/operator"
)

// operatorBuild is a frontend build whose imprint and privacy pages carry the
// placeholder of the operator.
func operatorBuild(t *testing.T) string {
	t.Helper()
	dir := writeFrontendBuild(t)
	for _, file := range operatorFiles() {
		page := `<!doctype html><html lang="` + strings.SplitN(file, "/", 2)[0] +
			`"><head><title>t</title><meta name="operator" content="` + operatorPlaceholder +
			`"></head><body>page:` + file + `</body></html>`
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(file)), []byte(page), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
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
