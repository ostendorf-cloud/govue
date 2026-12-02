// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package operator_test

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/govue/operator"
)

func fakeEnv(vars map[string]string) func(string) string {
	return func(key string) string { return vars[key] }
}

func validEnv() map[string]string {
	return map[string]string{
		operator.EnvName:       "Example Operator",
		operator.EnvStreet:     "Example Street 1",
		operator.EnvPostalCode: "12345",
		operator.EnvCity:       "Example City",
		operator.EnvEmail:      "operator@example.com",
	}
}

func withEnv(overrides map[string]string) map[string]string {
	env := validEnv()
	maps.Copy(env, overrides)
	return env
}

func validOperator() operator.Operator {
	return operator.Operator{
		Name:       "Example Operator",
		Street:     "Example Street 1",
		PostalCode: "12345",
		City:       "Example City",
		Email:      "operator@example.com",
	}
}

// char is one character by code point, so the source holds no invisible one.
func char(r rune) string { return string(r) }

// fieldErrors collects every *FieldError of a joined error.
func fieldErrors(err error) []*operator.FieldError {
	var out []*operator.FieldError
	var walk func(error)
	walk = func(e error) {
		//nolint:errorlint // errors.As finds only the first of a joined error, this walks all of them
		switch x := e.(type) {
		case nil:
		case *operator.FieldError:
			out = append(out, x)
		case interface{ Unwrap() []error }:
			for _, inner := range x.Unwrap() {
				walk(inner)
			}
		case interface{ Unwrap() error }:
			walk(x.Unwrap())
		}
	}
	walk(err)
	return out
}

func TestLoad(t *testing.T) {
	t.Parallel()

	got, err := operator.Load(fakeEnv(validEnv()))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got != validOperator() {
		t.Errorf("operator differs from the environment")
	}
}

func TestLoad_everyField(t *testing.T) {
	t.Parallel()

	got, err := operator.Load(fakeEnv(withEnv(map[string]string{
		operator.EnvCountry:            "Example Country",
		operator.EnvPhone:              "+49 000 0000000",
		operator.EnvRepresentative:     "Example Representative",
		operator.EnvRegister:           "Example Register 1",
		operator.EnvVATID:              "XX000000000",
		operator.EnvContentResponsible: "Example Editor",
		operator.EnvDataProtection:     "privacy@example.com",
		operator.EnvName:               "  Example Operator \n",
	})))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	want := validOperator()
	want.Country = "Example Country"
	want.Phone = "+49 000 0000000"
	want.Representative = "Example Representative"
	want.Register = "Example Register 1"
	want.VATID = "XX000000000"
	want.ContentResponsible = "Example Editor"
	want.DataProtection = "privacy@example.com"
	if got != want {
		t.Errorf("operator differs from the environment, a value is not read or not trimmed")
	}
}

func TestLoad_missingRequired(t *testing.T) {
	t.Parallel()

	for _, variable := range []string{
		operator.EnvName, operator.EnvStreet, operator.EnvPostalCode, operator.EnvCity, operator.EnvEmail,
	} {
		t.Run(variable, func(t *testing.T) {
			t.Parallel()

			env := validEnv()
			delete(env, variable)

			_, err := operator.Load(fakeEnv(env))
			if !errors.Is(err, operator.ErrRequired) {
				t.Fatalf("err = %v, want ErrRequired", err)
			}
			problems := fieldErrors(err)
			if len(problems) != 1 || problems[0].Variable != variable {
				t.Errorf("problems = %v, want one for %s", problems, variable)
			}
			if !strings.Contains(err.Error(), variable+": is required") {
				t.Errorf("error does not name the variable: %v", err)
			}
		})
	}
}

func TestLoad_blankIsMissing(t *testing.T) {
	t.Parallel()

	_, err := operator.Load(fakeEnv(withEnv(map[string]string{operator.EnvCity: " \t "})))
	if !errors.Is(err, operator.ErrRequired) {
		t.Fatalf("err = %v, want ErrRequired", err)
	}
}

func TestLoad_reportsEveryProblemAtOnce(t *testing.T) {
	t.Parallel()

	_, err := operator.Load(fakeEnv(map[string]string{operator.EnvPhone: "[Phone]"}))
	if err == nil {
		t.Fatal("want an error")
	}

	var got []string
	for _, problem := range fieldErrors(err) {
		got = append(got, problem.Variable)
	}
	want := []string{
		operator.EnvName, operator.EnvStreet, operator.EnvPostalCode, operator.EnvCity, operator.EnvEmail,
		operator.EnvPhone,
	}
	if !slices.Equal(got, want) {
		t.Errorf("variables = %v, want %v", got, want)
	}
}

func TestLoad_refusedValues(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		variable string
		value    string
		want     error
	}{
		{name: "longest value passes the length rule", variable: operator.EnvName, value: strings.Repeat("a", operator.MaxFieldLength)},
		{name: "one character too long", variable: operator.EnvName, value: strings.Repeat("a", operator.MaxFieldLength+1), want: operator.ErrTooLong},
		{name: "length counts characters", variable: operator.EnvName, value: strings.Repeat("ü", operator.MaxFieldLength)},
		{name: "newline inside", variable: operator.EnvStreet, value: "Street 1\nCity", want: operator.ErrControlChar},
		{name: "NUL inside", variable: operator.EnvStreet, value: "Street\x001", want: operator.ErrControlChar},
		{name: "bidi override inside", variable: operator.EnvName, value: "Example" + char(0x202e) + "Operator", want: operator.ErrControlChar},
		{name: "invalid UTF-8", variable: operator.EnvCity, value: "Ci\xffty", want: operator.ErrInvalidUTF8},
		{name: "bracketed placeholder", variable: operator.EnvStreet, value: "[Street]", want: operator.ErrPlaceholder},
		{name: "todo", variable: operator.EnvName, value: "ToDo", want: operator.ErrPlaceholder},
		{name: "tbd", variable: operator.EnvCountry, value: "TBD", want: operator.ErrPlaceholder},
		{name: "change me", variable: operator.EnvPhone, value: "Change Me", want: operator.ErrPlaceholder},
		{name: "placeholder word inside a longer value", variable: operator.EnvName, value: "Todo Example GmbH"},
		{name: "email without at", variable: operator.EnvEmail, value: "operator.example.com", want: operator.ErrInvalidEmail},
		{name: "email without local part", variable: operator.EnvEmail, value: "@example.com", want: operator.ErrInvalidEmail},
		{name: "email with two at", variable: operator.EnvEmail, value: "a@b@example.com", want: operator.ErrInvalidEmail},
		{name: "email with a space", variable: operator.EnvEmail, value: "a b@example.com", want: operator.ErrInvalidEmail},
		{name: "email without a dot in the domain", variable: operator.EnvEmail, value: "a@localhost", want: operator.ErrInvalidEmail},
		{name: "optional email like value is not checked", variable: operator.EnvDataProtection, value: "no address here"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := operator.Load(fakeEnv(withEnv(map[string]string{tt.variable: tt.value})))
			if tt.want == nil {
				if err != nil {
					t.Fatalf("Load: %v", err)
				}
				return
			}
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			problems := fieldErrors(err)
			if len(problems) != 1 || problems[0].Variable != tt.variable {
				t.Errorf("problems = %v, want one for %s", problems, tt.variable)
			}
			// The value is never quoted, not even a part of it.
			if trimmed := strings.TrimSpace(tt.value); strings.Contains(err.Error(), trimmed) {
				t.Errorf("error quotes the value: %v", err)
			}
		})
	}
}

func TestLoad_errorNeverQuotesAValue(t *testing.T) {
	t.Parallel()

	secret := "hunter2-not-an-address"
	_, err := operator.Load(fakeEnv(withEnv(map[string]string{
		operator.EnvEmail: secret,
		operator.EnvName:  "[" + secret + "]",
		operator.EnvPhone: strings.Repeat(secret, 20),
	})))
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error quotes a value: %v", err)
	}
}

func TestOperator_Validate(t *testing.T) {
	t.Parallel()

	if err := validOperator().Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	err := (operator.Operator{}).Validate()
	if got := len(fieldErrors(err)); got != 5 {
		t.Errorf("problems of the zero operator = %d, want 5", got)
	}
}

// TestOperator_Validate_handBuilt pins that Validate applies the rules of Load
// to an Operator built by hand, which never went through the trimming of Load.
func TestOperator_Validate_handBuilt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		set   func(*operator.Operator)
		field string
		want  error
	}{
		{name: "blank required", set: func(o *operator.Operator) { o.Name = "" }, field: operator.EnvName, want: operator.ErrRequired},
		{name: "white space only required", set: func(o *operator.Operator) { o.City = "   " }, field: operator.EnvCity, want: operator.ErrRequired},
		{name: "white space only optional", set: func(o *operator.Operator) { o.Phone = " \t " }, field: operator.EnvPhone, want: operator.ErrNotTrimmed},
		{name: "leading space", set: func(o *operator.Operator) { o.Street = " Example Street 1" }, field: operator.EnvStreet, want: operator.ErrNotTrimmed},
		{name: "trailing newline", set: func(o *operator.Operator) { o.Street = "Example Street 1\n" }, field: operator.EnvStreet, want: operator.ErrNotTrimmed},
		{name: "padded placeholder", set: func(o *operator.Operator) { o.Name = " TODO " }, field: operator.EnvName, want: operator.ErrNotTrimmed},
		{name: "placeholder", set: func(o *operator.Operator) { o.Name = "TODO" }, field: operator.EnvName, want: operator.ErrPlaceholder},
		{name: "bracketed placeholder", set: func(o *operator.Operator) { o.Country = "[Country]" }, field: operator.EnvCountry, want: operator.ErrPlaceholder},
		{name: "bidi override", set: func(o *operator.Operator) { o.Name = "Example" + char(0x202e) + "Operator" }, field: operator.EnvName, want: operator.ErrControlChar},
		{name: "zero width space", set: func(o *operator.Operator) { o.Name = "Example" + char(0x200b) + "Operator" }, field: operator.EnvName, want: operator.ErrControlChar},
		{name: "byte order mark", set: func(o *operator.Operator) { o.City = char(0xfeff) + "City" }, field: operator.EnvCity, want: operator.ErrControlChar},
		{name: "line separator", set: func(o *operator.Operator) { o.City = "City" + char(0x2028) + "Town" }, field: operator.EnvCity, want: operator.ErrControlChar},
		{name: "paragraph separator", set: func(o *operator.Operator) { o.City = "City" + char(0x2029) + "Town" }, field: operator.EnvCity, want: operator.ErrControlChar},
		{name: "zero width non joiner stays allowed", set: func(o *operator.Operator) { o.Name = "می" + char(0x200c) + "خواهم" }},
		{name: "zero width joiner stays allowed", set: func(o *operator.Operator) { o.Name = "Example" + char(0x200d) + "Operator" }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			o := validOperator()
			tt.set(&o)

			err := o.Validate()
			if tt.want == nil {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			problems := fieldErrors(err)
			if len(problems) != 1 || problems[0].Variable != tt.field {
				t.Errorf("problems = %v, want one for %s", problems, tt.field)
			}
		})
	}
}

// TestOperator_Validate_oneErrorPerVariable pins that a value that breaks a
// field rule is not also reported as a bad email shape.
func TestOperator_Validate_oneErrorPerVariable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		email string
		want  error
	}{
		{name: "placeholder word", email: "TODO", want: operator.ErrPlaceholder},
		{name: "bracketed placeholder", email: "[email]", want: operator.ErrPlaceholder},
		{name: "white space only", email: "   ", want: operator.ErrRequired},
		{name: "leading space", email: " probe@example.org", want: operator.ErrNotTrimmed},
		{name: "shape only", email: "probe.example.org", want: operator.ErrInvalidEmail},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			o := validOperator()
			o.Email = tt.email

			problems := fieldErrors(o.Validate())
			if len(problems) != 1 {
				t.Fatalf("problems = %v, want exactly one", problems)
			}
			if problems[0].Variable != operator.EnvEmail || !errors.Is(problems[0], tt.want) {
				t.Errorf("problem = %v, want %s with %v", problems[0], operator.EnvEmail, tt.want)
			}
		})
	}
}

// TestOperator_heldByPointerPrintsNoValue pins the pattern the doc names: an
// Operator held by pointer in a struct of the site, exported or not, prints no
// value through fmt.
func TestOperator_heldByPointerPrintsNoValue(t *testing.T) {
	t.Parallel()

	o := validOperator()
	type exported struct{ Operator *operator.Operator }
	type unexported struct{ operator *operator.Operator }

	got := map[string]string{
		"exported field":   fmt.Sprintf("%+v", exported{&o}),
		"unexported field": fmt.Sprintf("%+v", unexported{&o}),
	}
	for name, out := range got {
		for _, value := range []string{o.Name, o.Street, o.City, o.Email} {
			if strings.Contains(out, value) {
				t.Errorf("%s shows a value: %q", name, out)
			}
		}
	}
}

func TestOperator_neverPrintsAValue(t *testing.T) {
	t.Parallel()

	o := validOperator()
	o.Phone = "+49 000 0000000"
	values := []string{o.Name, o.Street, o.PostalCode, o.City, o.Email, o.Phone}

	var text, jsonOut bytes.Buffer
	textLogger := slog.New(slog.NewTextHandler(&text, nil))
	jsonLogger := slog.New(slog.NewJSONHandler(&jsonOut, nil))
	textLogger.Info("loaded", "operator", o)
	textLogger.Info("loaded", slog.Any("operator", &o))
	textLogger.Info("loaded", slog.Group("config", slog.Any("operator", o)))
	jsonLogger.Info("loaded", "operator", o)

	outputs := map[string]string{
		"%v":        fmt.Sprintf("%v", o),
		"%+v":       fmt.Sprintf("%+v", o),
		"%#v":       fmt.Sprintf("%#v", o),
		"%s":        fmt.Sprintf("%s", o),
		"%v of ptr": fmt.Sprintf("%v", &o),
		"%v of cfg": fmt.Sprintf("%+v", struct{ Operator operator.Operator }{o}),
		"Println":   fmt.Sprintln(o),
		"text log":  text.String(),
		"json log":  jsonOut.String(),
	}
	for name, out := range outputs {
		for _, value := range values {
			if strings.Contains(out, value) {
				t.Errorf("%s shows a value: %q", name, out)
			}
		}
	}
	if !strings.Contains(text.String(), "redacted") {
		t.Errorf("log record = %q, want the fixed text", text.String())
	}
}
