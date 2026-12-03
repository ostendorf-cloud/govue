// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package oidc

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// env is a fake environment, so no test reads or writes the real one.
type env map[string]string

func (e env) get(key string) string { return e[key] }

func writeSecret(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "client-secret")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// twoProviders is the scheme of the docs: a list, a shared redirect base and
// one block per name.
func twoProviders() env {
	return env{
		"OIDC_PROVIDERS":         "keycloak, example-cloud",
		"OIDC_REDIRECT_BASE_URL": "https://catalogue.example.test/",

		"OIDC_KEYCLOAK_ISSUER":        "https://id.example.test/realms/apps",
		"OIDC_KEYCLOAK_CLIENT_ID":     "catalogue",
		"OIDC_KEYCLOAK_CLIENT_SECRET": "keycloak-secret-sentinel",

		"OIDC_EXAMPLE_CLOUD_ISSUER":        "https://login.example-cloud.test",
		"OIDC_EXAMPLE_CLOUD_CLIENT_ID":     "catalogue-cloud",
		"OIDC_EXAMPLE_CLOUD_CLIENT_SECRET": "cloud-secret-sentinel",
		"OIDC_EXAMPLE_CLOUD_NAME":          "Example Cloud",
	}
}

func TestEnvPrefix(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]string{
		"keycloak":      "OIDC_KEYCLOAK",
		"example-cloud": "OIDC_EXAMPLE_CLOUD",
		"idp2":          "OIDC_IDP2",
	} {
		if got := EnvPrefix(name); got != want {
			t.Errorf("EnvPrefix(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestLoadConfigsReadsSeveralProviders(t *testing.T) {
	t.Parallel()

	configs, err := LoadConfigs(twoProviders().get)
	if err != nil {
		t.Fatalf("LoadConfigs: %v", err)
	}
	if len(configs) != 2 {
		t.Fatalf("%d providers, want 2", len(configs))
	}

	first, second := configs[0], configs[1]
	if first.Name != "keycloak" || second.Name != "example-cloud" {
		t.Errorf("names = %q, %q, want the order of the list", first.Name, second.Name)
	}
	if first.Config.Issuer != "https://id.example.test/realms/apps" || first.Config.ClientID != "catalogue" ||
		first.Config.ClientSecret != "keycloak-secret-sentinel" {
		t.Errorf("first provider = %+v", first.Config)
	}
	// The base URL has its trailing slash dropped and the callback path of the
	// name added.
	if got := first.Config.RedirectURL; got != "https://catalogue.example.test/login/keycloak/callback" {
		t.Errorf("redirect = %q", got)
	}
	if got := second.Config.RedirectURL; got != "https://catalogue.example.test/login/example-cloud/callback" {
		t.Errorf("redirect = %q", got)
	}
	if first.Label != "" || second.Label != "Example Cloud" {
		t.Errorf("labels = %q, %q", first.Label, second.Label)
	}

	set, err := LoadSet(twoProviders().get)
	if err != nil {
		t.Fatalf("LoadSet: %v", err)
	}
	if got, want := set.Names(), []string{"keycloak", "example-cloud"}; !slices.Equal(got, want) {
		t.Errorf("Names = %v, want %v", got, want)
	}
}

func TestLoadConfigsReadsOneProvider(t *testing.T) {
	t.Parallel()

	e := twoProviders()
	e["OIDC_PROVIDERS"] = "keycloak"
	configs, err := LoadConfigs(e.get)
	if err != nil {
		t.Fatalf("LoadConfigs: %v", err)
	}
	if len(configs) != 1 || configs[0].Name != "keycloak" {
		t.Fatalf("configs = %+v, want only keycloak", configs)
	}
}

func TestLoadConfigsPrefersAProvidersOwnRedirectURL(t *testing.T) {
	t.Parallel()

	e := twoProviders()
	e["OIDC_KEYCLOAK_REDIRECT_URL"] = "https://other.example.test/back"
	configs, err := LoadConfigs(e.get)
	if err != nil {
		t.Fatalf("LoadConfigs: %v", err)
	}
	if got := configs[0].Config.RedirectURL; got != "https://other.example.test/back" {
		t.Errorf("redirect = %q, want the provider's own", got)
	}
	if got := configs[1].Config.RedirectURL; !strings.HasSuffix(got, "/login/example-cloud/callback") {
		t.Errorf("redirect = %q, want the one built from the base", got)
	}
}

func TestLoadConfigsReadsASecretFile(t *testing.T) {
	t.Parallel()

	e := twoProviders()
	delete(e, "OIDC_KEYCLOAK_CLIENT_SECRET")
	e["OIDC_KEYCLOAK_CLIENT_SECRET_FILE"] = writeSecret(t, "  file-secret-sentinel\n")

	configs, err := LoadConfigs(e.get)
	if err != nil {
		t.Fatalf("LoadConfigs: %v", err)
	}
	if got := configs[0].Config.ClientSecret; got != "file-secret-sentinel" {
		t.Errorf("secret = %q, want the trimmed content of the file", got)
	}
}

func TestLoadConfigsRefusesWhatIsWrong(t *testing.T) {
	t.Parallel()

	emptyFile := writeSecret(t, " \n")
	secretFile := writeSecret(t, "file-secret-sentinel")
	missingFile := filepath.Join(t.TempDir(), "gone")

	cases := []struct {
		name   string
		adjust func(env)
		want   []SetCode
		// variables are the variables the errors name, in order.
		variables []string
	}{
		{
			"a partial provider",
			func(e env) {
				delete(e, "OIDC_EXAMPLE_CLOUD_CLIENT_ID")
				delete(e, "OIDC_EXAMPLE_CLOUD_CLIENT_SECRET")
			},
			[]SetCode{CodeMissing, CodeMissing},
			[]string{"OIDC_EXAMPLE_CLOUD_CLIENT_ID", "OIDC_EXAMPLE_CLOUD_CLIENT_SECRET"},
		},
		{
			"a listed provider without any variable",
			func(e env) { e["OIDC_PROVIDERS"] = "keycloak, example-cloud, gitea" },
			// The redirect comes from the shared base, so it is not missing.
			[]SetCode{CodeMissing, CodeMissing, CodeMissing},
			[]string{"OIDC_GITEA_ISSUER", "OIDC_GITEA_CLIENT_ID", "OIDC_GITEA_CLIENT_SECRET"},
		},
		{
			"no redirect base and no redirect URL",
			func(e env) { delete(e, "OIDC_REDIRECT_BASE_URL") },
			[]SetCode{CodeMissing, CodeMissing},
			[]string{"OIDC_KEYCLOAK_REDIRECT_URL", "OIDC_EXAMPLE_CLOUD_REDIRECT_URL"},
		},
		{
			"a secret and its file twin",
			func(e env) { e["OIDC_KEYCLOAK_CLIENT_SECRET_FILE"] = secretFile },
			[]SetCode{CodeConflict},
			[]string{"OIDC_KEYCLOAK_CLIENT_SECRET"},
		},
		{
			"a secret file that is missing",
			func(e env) {
				delete(e, "OIDC_KEYCLOAK_CLIENT_SECRET")
				e["OIDC_KEYCLOAK_CLIENT_SECRET_FILE"] = missingFile
			},
			[]SetCode{CodeInvalid},
			[]string{"OIDC_KEYCLOAK_CLIENT_SECRET_FILE"},
		},
		{
			"a secret file that is empty",
			func(e env) {
				delete(e, "OIDC_KEYCLOAK_CLIENT_SECRET")
				e["OIDC_KEYCLOAK_CLIENT_SECRET_FILE"] = emptyFile
			},
			[]SetCode{CodeInvalid},
			[]string{"OIDC_KEYCLOAK_CLIENT_SECRET_FILE"},
		},
		{
			"an invalid name in the list",
			func(e env) { e["OIDC_PROVIDERS"] = "keycloak, Bad_Name-sentinel" },
			[]SetCode{CodeName},
			[]string{EnvProviders},
		},
		{
			"the reserved name in the list",
			func(e env) { e["OIDC_PROVIDERS"] = "keycloak, callback" },
			[]SetCode{CodeName},
			[]string{EnvProviders},
		},
		{
			"a name twice in the list",
			func(e env) { e["OIDC_PROVIDERS"] = "keycloak, example-cloud, keycloak" },
			[]SetCode{CodeDuplicate},
			[]string{EnvProviders},
		},
		{
			"the single provider variables next to the list",
			func(e env) {
				e["OIDC_ISSUER"] = "https://id.example.test"
				e["OIDC_CLIENT_SECRET"] = "legacy-secret-sentinel"
			},
			[]SetCode{CodeConflict, CodeConflict},
			[]string{"OIDC_ISSUER", "OIDC_CLIENT_SECRET"},
		},
		{
			"a redirect base that is not https",
			func(e env) { e["OIDC_REDIRECT_BASE_URL"] = "http://catalogue.example.test" },
			[]SetCode{CodeInvalid},
			[]string{EnvRedirectBase},
		},
		{
			"a redirect base with a query",
			func(e env) { e["OIDC_REDIRECT_BASE_URL"] = "https://catalogue.example.test/?next=sentinel" },
			[]SetCode{CodeInvalid},
			[]string{EnvRedirectBase},
		},
		{
			"a redirect base with a fragment",
			func(e env) { e["OIDC_REDIRECT_BASE_URL"] = "https://catalogue.example.test/#fragment-sentinel" },
			[]SetCode{CodeInvalid},
			[]string{EnvRedirectBase},
		},
		{
			"a redirect base with userinfo",
			func(e env) { e["OIDC_REDIRECT_BASE_URL"] = "https://user:base-secret-sentinel@catalogue.example.test" },
			[]SetCode{CodeInvalid},
			[]string{EnvRedirectBase},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			e := twoProviders()
			tc.adjust(e)
			configs, err := LoadConfigs(e.get)
			if err == nil {
				t.Fatal("a wrong environment was accepted")
			}
			if configs != nil {
				t.Error("configs came back with the error")
			}
			if got := setCodes(err); !slices.Equal(got, tc.want) {
				t.Errorf("codes = %v, want %v (error: %v)", got, tc.want, err)
			}
			var variables []string
			for _, found := range setErrors(err) {
				variables = append(variables, found.Variable)
			}
			if !slices.Equal(variables, tc.variables) {
				t.Errorf("variables = %v, want %v", variables, tc.variables)
			}

			// No value of the environment is in the error text.
			for _, value := range []string{
				"keycloak-secret-sentinel", "cloud-secret-sentinel", "legacy-secret-sentinel",
				"file-secret-sentinel", "Bad_Name-sentinel", "base-secret-sentinel", "fragment-sentinel",
				"next=sentinel", secretFile, emptyFile, missingFile,
				filepath.Dir(missingFile), "catalogue.example.test", "id.example.test",
			} {
				if strings.Contains(err.Error(), value) {
					t.Errorf("the error holds a value of the environment (%q): %v", value, err)
				}
			}
		})
	}
}

func TestLoadConfigsKeepsTheCauseOfAFileProblem(t *testing.T) {
	t.Parallel()

	e := twoProviders()
	delete(e, "OIDC_KEYCLOAK_CLIENT_SECRET")
	e["OIDC_KEYCLOAK_CLIENT_SECRET_FILE"] = filepath.Join(t.TempDir(), "gone")

	_, err := LoadConfigs(e.get)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error = %v, want one that wraps fs.ErrNotExist", err)
	}
}

func TestLoadSetNamesAProviderThatNewRefuses(t *testing.T) {
	t.Parallel()

	e := twoProviders()
	e["OIDC_KEYCLOAK_ISSUER"] = "http://user:hunter2-issuer-sentinel@id.example.test/realms/apps"

	set, err := LoadSet(e.get)
	if err == nil || set != nil {
		t.Fatalf("LoadSet = %v, %v, want an error", set, err)
	}
	if got := setCodes(err); !slices.Equal(got, []SetCode{CodeInvalid}) {
		t.Errorf("codes = %v, want one invalid", got)
	}
	if !strings.Contains(err.Error(), `"keycloak"`) {
		t.Errorf("the error does not name the provider: %v", err)
	}
	for _, value := range []string{"hunter2-issuer-sentinel", "keycloak-secret-sentinel"} {
		if strings.Contains(err.Error(), value) {
			t.Errorf("the error holds a value of the environment (%q): %v", value, err)
		}
	}
}

func TestLoadConfigsMapsTheSingleProviderVariables(t *testing.T) {
	t.Parallel()

	e := env{
		"OIDC_ISSUER":        "https://id.example.test/realms/apps",
		"OIDC_CLIENT_ID":     "catalogue",
		"OIDC_CLIENT_SECRET": "legacy-secret-sentinel",
		"OIDC_REDIRECT_URL":  "https://catalogue.example.test/login/callback",
	}
	configs, err := LoadConfigs(e.get)
	if err != nil {
		t.Fatalf("LoadConfigs: %v", err)
	}
	if len(configs) != 1 || configs[0].Name != LegacyName {
		t.Fatalf("configs = %+v, want one provider called %q", configs, LegacyName)
	}
	if got := configs[0].Config; got.Issuer != e["OIDC_ISSUER"] || got.ClientID != "catalogue" ||
		got.ClientSecret != "legacy-secret-sentinel" || got.RedirectURL != e["OIDC_REDIRECT_URL"] {
		t.Errorf("config = %+v", got)
	}
}

func TestLoadConfigsReadsTheSingleProviderSecretFromAFile(t *testing.T) {
	t.Parallel()

	e := env{
		"OIDC_ISSUER":             "https://id.example.test/realms/apps",
		"OIDC_CLIENT_ID":          "catalogue",
		"OIDC_CLIENT_SECRET_FILE": writeSecret(t, "file-secret-sentinel\n"),
		"OIDC_REDIRECT_URL":       "https://catalogue.example.test/login/callback",
	}
	configs, err := LoadConfigs(e.get)
	if err != nil {
		t.Fatalf("LoadConfigs: %v", err)
	}
	if got := configs[0].Config.ClientSecret; got != "file-secret-sentinel" {
		t.Errorf("secret = %q", got)
	}
}

func TestLoadConfigsRefusesAPartialSingleProvider(t *testing.T) {
	t.Parallel()

	_, err := LoadConfigs(env{"OIDC_ISSUER": "https://id.example.test/realms/apps"}.get)
	want := []string{"OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URL"}
	var got []string
	for _, found := range setErrors(err) {
		if found.Code != CodeMissing {
			t.Errorf("code = %q, want missing", found.Code)
		}
		got = append(got, found.Variable)
	}
	if !slices.Equal(got, want) {
		t.Errorf("variables = %v, want %v", got, want)
	}
}

// The base is read for a list of providers only. A value anywhere else would
// be ignored without a word, so it is an error that names the variable.
func TestLoadConfigsRefusesARedirectBaseWithoutAList(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		env  env
		want []SetCode
	}{
		{
			name: "next to the single provider variables",
			env: env{
				"OIDC_ISSUER":        "https://id.example.test/realms/apps",
				"OIDC_CLIENT_ID":     "catalogue",
				"OIDC_CLIENT_SECRET": "legacy-secret-sentinel",
				"OIDC_REDIRECT_URL":  "https://catalogue.example.test/login/callback",

				"OIDC_REDIRECT_BASE_URL": "https://catalogue.example.test",
			},
			want: []SetCode{CodeConflict},
		},
		{
			name: "with no provider at all",
			env:  env{"OIDC_REDIRECT_BASE_URL": "https://catalogue.example.test"},
			want: []SetCode{CodeInvalid},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			configs, err := LoadConfigs(tc.env.get)
			if err == nil {
				t.Fatal("a redirect base without a list was accepted")
			}
			if configs != nil {
				t.Error("configs came back with the error")
			}
			if got := setCodes(err); !slices.Equal(got, tc.want) {
				t.Errorf("codes = %v, want %v (error: %v)", got, tc.want, err)
			}
			found := setErrors(err)
			if len(found) != 1 || found[0].Variable != EnvRedirectBase {
				t.Errorf("errors = %v, want one that names %s", found, EnvRedirectBase)
			}
			for _, value := range []string{"catalogue.example.test", "legacy-secret-sentinel", "id.example.test"} {
				if strings.Contains(err.Error(), value) {
					t.Errorf("the error holds a value of the environment (%q): %v", value, err)
				}
			}
		})
	}
}

func TestLoadConfigsWithNothingSetIsEmptyAndNoError(t *testing.T) {
	t.Parallel()

	for name, getenv := range map[string]func(string) string{
		"an empty environment": env{}.get,
		"blank values":         env{"OIDC_PROVIDERS": " , ", "OIDC_ISSUER": "  "}.get,
		"a nil lookup":         nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			configs, err := LoadConfigs(getenv)
			if err != nil || len(configs) != 0 {
				t.Errorf("LoadConfigs = %v, %v, want nothing", configs, err)
			}
			set, err := LoadSet(getenv)
			if err != nil || set.Len() != 0 {
				t.Errorf("LoadSet = %v, %v, want an empty set", set, err)
			}
		})
	}
}
