// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"fmt"
	"html"
	"io/fs"
	"strings"
)

// tokenPrefix starts every token [Operator.Fill] replaces. A token ends with
// the first double underscore after the prefix.
const tokenPrefix = "__GOVUE_OPERATOR_"

// The prefixes of the two tokens around an optional line.
const (
	beginPrefix = "BEGIN_"
	endPrefix   = "END_"
)

// maxTokenName is the longest name between the prefix and the closing double
// underscore. The longest field name is far shorter, so a longer run is no
// token and is never quoted in an error.
const maxTokenName = 64

// fillField is one field of [Operator] as the tokens name it. The key is the
// JSON name in upper snake case, the same text as the suffix of the variable.
type fillField struct {
	key      string
	optional bool
	value    func(Operator) string
}

// fillFields are the twelve fields, in the order of the JSON names: name,
// street, postalCode, city, email, then country, phone, representative,
// register, vatId, contentResponsible and dataProtection.
var fillFields = []fillField{
	{key: "NAME", value: func(o Operator) string { return o.Name }},
	{key: "STREET", value: func(o Operator) string { return o.Street }},
	{key: "POSTAL_CODE", value: func(o Operator) string { return o.PostalCode }},
	{key: "CITY", value: func(o Operator) string { return o.City }},
	{key: "EMAIL", value: func(o Operator) string { return o.Email }},
	{key: "COUNTRY", optional: true, value: func(o Operator) string { return o.Country }},
	{key: "PHONE", optional: true, value: func(o Operator) string { return o.Phone }},
	{key: "REPRESENTATIVE", optional: true, value: func(o Operator) string { return o.Representative }},
	{key: "REGISTER", optional: true, value: func(o Operator) string { return o.Register }},
	{key: "VAT_ID", optional: true, value: func(o Operator) string { return o.VATID }},
	{key: "CONTENT_RESPONSIBLE", optional: true, value: func(o Operator) string { return o.ContentResponsible }},
	{key: "DATA_PROTECTION", optional: true, value: func(o Operator) string { return o.DataProtection }},
}

// fieldByKey finds the field a token names.
func fieldByKey(key string) (fillField, bool) {
	for _, f := range fillFields {
		if f.key == key {
			return f, true
		}
	}
	return fillField{}, false
}

// Fill returns build with the operator written into the text of each of
// files, or of DefaultFile when none is named. It is the way to an imprint and
// a privacy page that name the operator without JavaScript: the prerendered
// page carries tokens as text, and the server fills them when it starts, so no
// operator fact is part of the build.
//
// A field token is the JSON name of the field in upper snake case between
// __GOVUE_OPERATOR_ and a double underscore, for example
// __GOVUE_OPERATOR_NAME__, __GOVUE_OPERATOR_POSTAL_CODE__ or
// __GOVUE_OPERATOR_VAT_ID__. Fill replaces it with the value escaped by
// html.EscapeString, for a text node of the page. An optional field also has
// a line: the text between __GOVUE_OPERATOR_BEGIN_PHONE__ and
// __GOVUE_OPERATOR_END_PHONE__, for example, is removed with both tokens when
// the value is empty, and only the two tokens are removed when it is set.
// Lines do not nest. A line holds any text, other field tokens included.
//
// Fill refuses an invalid operator, an operator with a value that holds the
// text __GOVUE_OPERATOR_, which [Operator.Inject] may already have written
// into the page, a file that is missing, a file with no
// token at all, a token for an unknown field, a line for a required field, a
// nested line and a begin or end token without its partner, because such a
// build would serve a page with a raw token or with no operator. An error
// names the file and the rule and never a value. The result serves the changed
// files from memory and every other name from build, like [Operator.Inject],
// and the two compose on one file in either order.
func (o Operator) Fill(build fs.FS, files ...string) (fs.FS, error) {
	if len(files) == 0 {
		files = []string{DefaultFile}
	}
	if err := o.Validate(); err != nil {
		return nil, fmt.Errorf("operator: %w", err)
	}
	for _, f := range fillFields {
		if strings.Contains(f.value(o), tokenPrefix) {
			return nil, fmt.Errorf("operator: OPERATOR_%s must not contain the token text %s", f.key, tokenPrefix)
		}
	}
	filled := make(map[string][]byte, len(files))
	for _, name := range files {
		raw, err := fs.ReadFile(build, name)
		if err != nil {
			return nil, fmt.Errorf("operator: read %s: %w", name, err)
		}
		out, err := o.fill(string(raw))
		if err != nil {
			return nil, fmt.Errorf("operator: %s: %w", name, err)
		}
		filled[name] = []byte(out)
	}
	return withFiles(build, filled), nil
}

// fill replaces every token of page in one pass, so a value is never filled a
// second time. Fill refuses a value with token text before this. Its errors
// name the rule and, for a well formed token, the token, never a value.
func (o Operator) fill(page string) (string, error) {
	var (
		out    strings.Builder
		tokens int
		// line is the key of the open optional line, empty outside one.
		line string
		// drop is true inside a line whose value is empty.
		drop bool
	)
	rest := page
	for {
		i := strings.Index(rest, tokenPrefix)
		if i < 0 {
			break
		}
		if !drop {
			out.WriteString(rest[:i])
		}
		name, after, err := tokenName(rest[i+len(tokenPrefix):])
		if err != nil {
			return "", err
		}
		rest = after
		tokens++

		switch {
		case strings.HasPrefix(name, beginPrefix):
			f, err := optionalField(name, strings.TrimPrefix(name, beginPrefix))
			if err != nil {
				return "", err
			}
			if line != "" {
				return "", fmt.Errorf("the line %s opens inside the line %s, lines do not nest", f.key, line)
			}
			line = f.key
			drop = f.value(o) == ""
		case strings.HasPrefix(name, endPrefix):
			f, err := optionalField(name, strings.TrimPrefix(name, endPrefix))
			if err != nil {
				return "", err
			}
			if line != f.key {
				return "", fmt.Errorf("the token %s%s__ closes no open line %s", tokenPrefix, name, f.key)
			}
			line, drop = "", false
		default:
			f, ok := fieldByKey(name)
			if !ok {
				return "", fmt.Errorf("the token %s%s__ names no field of the operator", tokenPrefix, name)
			}
			if !drop {
				out.WriteString(html.EscapeString(f.value(o)))
			}
		}
	}
	if line != "" {
		return "", fmt.Errorf("the line %s is not closed with %s%s%s__", line, tokenPrefix, endPrefix, line)
	}
	if tokens == 0 {
		return "", fmt.Errorf("the page carries no %s token", tokenPrefix)
	}
	out.WriteString(rest)
	return out.String(), nil
}

// tokenName reads the name of a token from s, the text right after the
// prefix, and returns the text after the closing double underscore. A name is
// upper case letters, digits and single underscores. Anything else is a
// malformed token, refused without quoting it.
func tokenName(s string) (name, rest string, err error) {
	end := strings.Index(s, "__")
	if end <= 0 || end > maxTokenName {
		return "", "", fmt.Errorf("a %s token is not closed with a double underscore", tokenPrefix)
	}
	name = s[:end]
	for _, r := range name {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			return "", "", fmt.Errorf("a %s token holds a character other than A to Z, 0 to 9 and _", tokenPrefix)
		}
	}
	return name, s[end+2:], nil
}

// optionalField is the optional field a begin or end token names.
func optionalField(name, key string) (fillField, error) {
	f, ok := fieldByKey(key)
	if !ok {
		return fillField{}, fmt.Errorf("the token %s%s__ names no field of the operator", tokenPrefix, name)
	}
	if !f.optional {
		return fillField{}, fmt.Errorf("the token %s%s__ marks a line of a required field, which is never empty", tokenPrefix, name)
	}
	return f, nil
}
