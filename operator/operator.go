// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

// Package operator loads the operator data of the imprint and the privacy
// page from the environment and hands it to the served page.
//
// The operator is the person or the company the imprint names and the
// controller the privacy page names. No site writes it into the repository.
// The deployment supplies it, so one image serves any operator. govue ships
// no legal text, only the way the values reach the page.
//
// Five variables are required and seven are optional:
//
//	OPERATOR_NAME                 required, the name of the operator
//	OPERATOR_STREET               required
//	OPERATOR_POSTAL_CODE          required
//	OPERATOR_CITY                 required
//	OPERATOR_EMAIL                required, one @ with text on both sides
//	OPERATOR_COUNTRY              optional
//	OPERATOR_PHONE                optional
//	OPERATOR_REPRESENTATIVE       optional
//	OPERATOR_REGISTER             optional
//	OPERATOR_VAT_ID               optional
//	OPERATOR_CONTENT_RESPONSIBLE  optional
//	OPERATOR_DATA_PROTECTION      optional
//
// An optional value that is empty leaves its line out of the page. A value is
// trimmed, at most [MaxFieldLength] characters, valid UTF-8, free of control
// and Unicode format characters (the zero width joiners excepted) and not a
// placeholder such as "[Postal address]" or "TODO". [Load] trims a value.
// [Operator.Validate] refuses one that is not trimmed and never repairs it.
//
// An error names the variable and the rule and never quotes a value.
// [Operator] guards its values against a log in these cases: it prints as a
// fixed text through every fmt verb except %p, when passed to fmt or slog
// directly or held in an exported field of a struct, and as a fixed text in a
// log record through [Operator.LogValue]. It does not guard a struct that
// holds it in an unexported field, or one a handler encodes with encoding/json,
// which both write the values. Hold a pointer to the Operator in your own
// struct and log the Operator itself, never the struct around it.
// [Operator.Inject], [Operator.AttributeValue] and [Operator.Fill] are the only
// ways to the data, and all three escape it for HTML. Inject writes it as JSON
// into a meta tag for the page script. Fill writes each value into the text of
// the page through a token, so the page names the operator without a script.
// The derived tokens EMAIL_HREF and PHONE_HREF are the exception: they write a
// mailto: or tel: target and belong in a double quoted attribute.
package operator

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ostendorf-cloud/govue/envconf"
)

// The environment variables, one per field of [Operator].
const (
	EnvName               = "OPERATOR_NAME"
	EnvStreet             = "OPERATOR_STREET"
	EnvPostalCode         = "OPERATOR_POSTAL_CODE"
	EnvCity               = "OPERATOR_CITY"
	EnvEmail              = "OPERATOR_EMAIL"
	EnvCountry            = "OPERATOR_COUNTRY"
	EnvPhone              = "OPERATOR_PHONE"
	EnvRepresentative     = "OPERATOR_REPRESENTATIVE"
	EnvRegister           = "OPERATOR_REGISTER"
	EnvVATID              = "OPERATOR_VAT_ID"
	EnvContentResponsible = "OPERATOR_CONTENT_RESPONSIBLE"
	EnvDataProtection     = "OPERATOR_DATA_PROTECTION"
)

// MaxFieldLength is the longest value of a field, in characters. The values
// end up in a tag of every served page, so a runaway value would bloat each
// response.
const MaxFieldLength = 300

// redacted is what every print of an [Operator] shows.
const redacted = "[operator redacted]"

// The reasons a field is refused. A [FieldError] wraps one of them.
var (
	ErrRequired     = errors.New("is required")
	ErrTooLong      = fmt.Errorf("must be at most %d characters", MaxFieldLength)
	ErrControlChar  = errors.New("must not contain a control or format character")
	ErrNotTrimmed   = errors.New("must not start or end with white space")
	ErrInvalidUTF8  = errors.New("must be valid UTF-8")
	ErrPlaceholder  = errors.New("is still a placeholder")
	ErrInvalidEmail = errors.New("must be an email address")
)

// FieldError is one refused field. It names the variable and the rule, never
// the value.
type FieldError struct {
	// Variable is the environment variable of the field.
	Variable string
	// Err is one of the Err values of this package.
	Err error
}

// Error is the variable and the rule.
func (e *FieldError) Error() string { return e.Variable + ": " + e.Err.Error() }

// Unwrap returns the rule.
func (e *FieldError) Unwrap() error { return e.Err }

// Operator is the real world operator behind a deployment. The JSON tags are
// the contract with the page, which reads the same shape back out of the tag
// that [Operator.Inject] fills. Operator is comparable.
type Operator struct {
	// Name, Street, PostalCode, City and Email are required. An imprint
	// without them names nobody.
	Name       string `json:"name"`
	Street     string `json:"street"`
	PostalCode string `json:"postalCode"`
	City       string `json:"city"`
	Email      string `json:"email"`

	// The rest is optional. An empty value leaves its line out of the page
	// instead of printing a placeholder.
	Country            string `json:"country,omitempty"`
	Phone              string `json:"phone,omitempty"`
	Representative     string `json:"representative,omitempty"`
	Register           string `json:"register,omitempty"`
	VATID              string `json:"vatId,omitempty"`
	ContentResponsible string `json:"contentResponsible,omitempty"`
	DataProtection     string `json:"dataProtection,omitempty"`
}

// Load reads the operator from the environment and checks it with
// [Operator.Validate]. It returns every problem in one error, so a deployment
// learns all its mistakes on the first start. The error names variables and
// never a value. getenv is os.Getenv when nil.
func Load(getenv func(string) string) (Operator, error) {
	l := envconf.New(getenv)
	o := Operator{
		Name:               l.String(EnvName, ""),
		Street:             l.String(EnvStreet, ""),
		PostalCode:         l.String(EnvPostalCode, ""),
		City:               l.String(EnvCity, ""),
		Email:              l.String(EnvEmail, ""),
		Country:            l.String(EnvCountry, ""),
		Phone:              l.String(EnvPhone, ""),
		Representative:     l.String(EnvRepresentative, ""),
		Register:           l.String(EnvRegister, ""),
		VATID:              l.String(EnvVATID, ""),
		ContentResponsible: l.String(EnvContentResponsible, ""),
		DataProtection:     l.String(EnvDataProtection, ""),
	}
	if err := errors.Join(l.Err(), o.Validate()); err != nil {
		return Operator{}, fmt.Errorf("operator: load config: %w", err)
	}
	return o, nil
}

// Validate checks every field and returns the [FieldError] of each refused
// one, joined, or nil. It never quotes a value.
func (o Operator) Validate() error {
	var problems []error
	// check reports whether the value passed.
	check := func(variable, value string, required bool) bool {
		err := checkField(value, required)
		if err != nil {
			problems = append(problems, &FieldError{Variable: variable, Err: err})
		}
		return err == nil
	}
	check(EnvName, o.Name, true)
	check(EnvStreet, o.Street, true)
	check(EnvPostalCode, o.PostalCode, true)
	check(EnvCity, o.City, true)
	// The shape check runs only when the field rules passed, so a value gets
	// one error.
	if check(EnvEmail, o.Email, true) && !looksLikeEmail(o.Email) {
		problems = append(problems, &FieldError{Variable: EnvEmail, Err: ErrInvalidEmail})
	}
	check(EnvCountry, o.Country, false)
	check(EnvPhone, o.Phone, false)
	check(EnvRepresentative, o.Representative, false)
	check(EnvRegister, o.Register, false)
	check(EnvVATID, o.VATID, false)
	check(EnvContentResponsible, o.ContentResponsible, false)
	check(EnvDataProtection, o.DataProtection, false)
	return errors.Join(problems...)
}

// AttributeValue is the operator as JSON, escaped for the value of a double
// quoted HTML attribute. The escape belongs here and not to the validator: a
// value that passes every rule can still hold a quote or an ampersand, and the
// document has to stay well formed whatever it holds. It returns the
// [FieldError]s of [Operator.Validate] when the operator is not valid, so no
// page is served without one.
func (o Operator) AttributeValue() (string, error) {
	if err := o.Validate(); err != nil {
		return "", fmt.Errorf("operator: %w", err)
	}
	encoded, err := json.Marshal(o)
	if err != nil {
		// Strings only, so this does not happen. The error holds no value.
		return "", errors.New("operator: encode operator")
	}
	return html.EscapeString(string(encoded)), nil
}

// String is a fixed text, so a print never shows a value.
func (o Operator) String() string { return redacted }

// GoString keeps %#v from printing a value.
func (o Operator) GoString() string { return redacted }

// Format makes every fmt verb print the fixed text, also %+v. The verb %p is
// the exception: fmt handles it before it calls Format, and go vet flags it on
// a value.
func (o Operator) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprint(f, redacted)
}

// LogValue is a fixed text, so no slog handler writes a value.
func (o Operator) LogValue() slog.Value { return slog.StringValue(redacted) }

// The zero width non joiner and joiner are format characters that scripts such
// as Persian and Indic need in a name, so they stay allowed, as in package mail.
const (
	zwnj = rune(0x200c)
	zwj  = rune(0x200d)
)

// checkField is the rule a value breaks, or nil. The first rule that fails
// wins. Load trims a value before it gets here, so a value that is not already
// trimmed comes from an Operator built by hand. It is refused and never
// repaired.
func checkField(value string, required bool) error {
	switch {
	case strings.TrimSpace(value) == "":
		if required {
			return ErrRequired
		}
		if value != "" {
			return ErrNotTrimmed
		}
	case value != strings.TrimSpace(value):
		return ErrNotTrimmed
	case !utf8.ValidString(value):
		return ErrInvalidUTF8
	case utf8.RuneCountInString(value) > MaxFieldLength:
		return ErrTooLong
	case strings.ContainsFunc(value, isHidden):
		return ErrControlChar
	case isPlaceholder(value):
		return ErrPlaceholder
	}
	return nil
}

// isHidden reports a control character, a Unicode format character (Cf, such
// as the bidi override U+202E or the zero width space U+200B) or a line or
// paragraph separator (Zl, Zp). They are invisible and let a value show
// something else than it holds. The zero width non joiner and joiner are the
// one exception.
func isHidden(r rune) bool {
	if unicode.IsControl(r) {
		return true
	}
	if r == zwnj || r == zwj {
		return false
	}
	return unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
}

// placeholderWords are the values a template or a half finished deployment
// leaves behind. The comparison ignores case.
var placeholderWords = []string{"todo", "tbd", "changeme", "change me", "fixme", "xxx"}

// isPlaceholder reports a fill in marker: bracketed text such as "[Postal
// address]", or one of the stand in words on its own.
func isPlaceholder(value string) bool {
	if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		return true
	}
	for _, word := range placeholderWords {
		if strings.EqualFold(value, word) {
			return true
		}
	}
	return false
}

// looksLikeEmail is a shape check, not a deliverability check: one "@" with
// text on both sides, a dot in the domain and no white space.
func looksLikeEmail(value string) bool {
	local, domain, found := strings.Cut(value, "@")
	if !found || local == "" || domain == "" || strings.Contains(domain, "@") {
		return false
	}
	return !strings.ContainsFunc(value, unicode.IsSpace) && strings.Contains(domain, ".")
}
