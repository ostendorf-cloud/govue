// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package oidc

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// setCodes walks a joined error and returns the code of every *SetError in it,
// in order.
func setCodes(err error) []SetCode {
	var codes []SetCode
	for _, e := range setErrors(err) {
		codes = append(codes, e.Code)
	}
	return codes
}

// setErrors returns every *SetError of a joined error, in order.
func setErrors(err error) []*SetError {
	var found []*SetError
	var walk func(error)
	walk = func(e error) {
		if e == nil {
			return
		}
		// A join holds several errors, so it is found and walked before
		// errors.As, which would stop at the first one. The join may sit behind
		// single wrappers.
		for cur := e; cur != nil; cur = errors.Unwrap(cur) {
			// A SetError ends the walk, its cause may be a join of its own.
			if _, isSet := any(cur).(*SetError); isSet {
				break
			}
			if multi, ok := any(cur).(interface{ Unwrap() []error }); ok {
				for _, inner := range multi.Unwrap() {
					walk(inner)
				}
				return
			}
		}
		var set *SetError
		if errors.As(e, &set) {
			found = append(found, set)
		}
	}
	walk(err)
	return found
}

func exampleConfig(name, label string) ProviderConfig {
	return ProviderConfig{
		Name:  name,
		Label: label,
		Config: Config{
			Issuer:       "https://id." + name + ".example.test/realms/apps",
			ClientID:     "catalogue-" + name,
			ClientSecret: "a client secret for " + name,
			RedirectURL:  "https://catalogue.example.test" + CallbackPath(name),
		},
	}
}

func TestValidName(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"one word", "keycloak", true},
		{"a dash", "example-cloud", true},
		{"digits after a letter", "idp2", true},
		{"a single letter", "a", true},
		{"the longest name", strings.Repeat("a", 32), true},
		{"empty", "", false},
		{"too long", strings.Repeat("a", 33), false},
		{"upper case", "Keycloak", false},
		{"leading digit", "2idp", false},
		{"leading dash", "-idp", false},
		{"trailing dash", "idp-", false},
		{"double dash", "a--b", false},
		{"underscore", "a_b", false},
		{"a slash", "a/b", false},
		{"a dot", "a.b", false},
		{"a space", "a b", false},
		{"a non ascii letter", "idpä", false},
		{"the reserved callback route", "callback", false},
		{"a name that only starts with the reserved one", "callback-two", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := ValidName(tc.in); got != tc.want {
				t.Errorf("ValidName(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestPaths(t *testing.T) {
	t.Parallel()

	if got := LoginPath("example-cloud"); got != "/login/example-cloud" {
		t.Errorf("LoginPath = %q", got)
	}
	if got := CallbackPath("example-cloud"); got != "/login/example-cloud/callback" {
		t.Errorf("CallbackPath = %q", got)
	}
}

func TestNewSetKeepsTheOrderAndTheLabels(t *testing.T) {
	t.Parallel()

	set, err := NewSet(
		exampleConfig("keycloak", ""),
		exampleConfig("example-cloud", "Example Cloud"),
	)
	if err != nil {
		t.Fatalf("NewSet: %v", err)
	}

	if got := set.Len(); got != 2 {
		t.Errorf("Len = %d, want 2", got)
	}
	if got, want := set.Names(), []string{"keycloak", "example-cloud"}; !slices.Equal(got, want) {
		t.Errorf("Names = %v, want %v", got, want)
	}
	if got := set.Label("keycloak"); got != "keycloak" {
		t.Errorf("Label without a label = %q, want the name", got)
	}
	if got := set.Label("example-cloud"); got != "Example Cloud" {
		t.Errorf("Label = %q", got)
	}
	if got := set.Label("missing"); got != "" {
		t.Errorf("Label of an unknown name = %q, want empty", got)
	}

	p, ok := set.Provider("example-cloud")
	if !ok || p.Issuer() != "https://id.example-cloud.example.test/realms/apps" {
		t.Errorf("Provider(example-cloud) = %v, %v", p, ok)
	}
	if _, ok := set.Provider("missing"); ok {
		t.Error("Provider found a name that was never configured")
	}

	// The slice is a copy, so a caller cannot reorder the set.
	names := set.Names()
	names[0] = "changed"
	if got := set.Names()[0]; got != "keycloak" {
		t.Errorf("Names handed out the internal slice, first is now %q", got)
	}
}

func TestNewSetAcceptsOneProvider(t *testing.T) {
	t.Parallel()

	set, err := NewSet(exampleConfig("keycloak", ""))
	if err != nil {
		t.Fatalf("NewSet: %v", err)
	}
	if set.Len() != 1 {
		t.Errorf("Len = %d, want 1", set.Len())
	}
}

func TestNewSetRefusesWhatIsWrongAtOnce(t *testing.T) {
	t.Parallel()

	badIssuer := exampleConfig("broken", "")
	badIssuer.Config.Issuer = "http://user:hunter2-issuer-sentinel@id.example.test/realms/apps"

	longLabel := exampleConfig("long", strings.Repeat("x", 65))
	controlLabel := exampleConfig("control", "Example\nCloud")
	badName := exampleConfig("ok", "")
	badName.Name = "Bad_Name-sentinel"

	cases := []struct {
		name    string
		configs []ProviderConfig
		want    []SetCode
	}{
		{"no provider", nil, []SetCode{CodeEmpty}},
		{"a duplicate name", []ProviderConfig{exampleConfig("keycloak", ""), exampleConfig("keycloak", "")}, []SetCode{CodeDuplicate}},
		{"an invalid name", []ProviderConfig{badName}, []SetCode{CodeName}},
		{"the reserved name", []ProviderConfig{exampleConfig("callback", "")}, []SetCode{CodeName}},
		{"an empty name", []ProviderConfig{exampleConfig("", "")}, []SetCode{CodeName}},
		{"a provider that New refuses", []ProviderConfig{badIssuer}, []SetCode{CodeInvalid}},
		{"a label that is too long", []ProviderConfig{longLabel}, []SetCode{CodeInvalid}},
		{"a label with a control character", []ProviderConfig{controlLabel}, []SetCode{CodeInvalid}},
		{
			"every problem at once",
			[]ProviderConfig{badName, exampleConfig("keycloak", ""), exampleConfig("keycloak", ""), badIssuer},
			[]SetCode{CodeName, CodeDuplicate, CodeInvalid},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			set, err := NewSet(tc.configs...)
			if err == nil {
				t.Fatal("a wrong set was accepted")
			}
			if set != nil {
				t.Error("a set came back with the error")
			}
			if got := setCodes(err); !slices.Equal(got, tc.want) {
				t.Errorf("codes = %v, want %v (error: %v)", got, tc.want, err)
			}
			for _, secret := range []string{"hunter2-issuer-sentinel", "Bad_Name-sentinel", "a client secret for"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the error holds a configured value: %v", err)
				}
			}
		})
	}
}

func TestNewSetNamesAnInvalidNameByPosition(t *testing.T) {
	t.Parallel()

	bad := exampleConfig("ok", "")
	bad.Name = "Bad Name"
	_, err := NewSet(exampleConfig("keycloak", ""), bad)

	found := setErrors(err)
	if len(found) != 1 || found[0].Code != CodeName || found[0].Index != 2 || found[0].Provider != "" {
		t.Fatalf("errors = %+v, want one name error at position 2 with no provider name", found)
	}
}

func TestAnEmptySetIsSafe(t *testing.T) {
	t.Parallel()

	for name, set := range map[string]*Set{"nil": nil, "zero": {}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if set.Len() != 0 || len(set.Names()) != 0 || set.Label("a") != "" {
				t.Error("an empty set holds something")
			}
			if _, ok := set.Provider("a"); ok {
				t.Error("an empty set found a provider")
			}
		})
	}
}

func TestSetErrorUnwrapsTheCause(t *testing.T) {
	t.Parallel()

	cause := errors.New("the cause")
	err := error(&SetError{Code: CodeInvalid, Variable: "OIDC_A_ISSUER", Err: cause})
	if !errors.Is(err, cause) {
		t.Error("SetError does not unwrap its cause")
	}
	var target *SetError
	if !errors.As(err, &target) || target.Variable != "OIDC_A_ISSUER" {
		t.Error("errors.As does not find the SetError")
	}
}
