// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package operator_test

import (
	"html"
	"io/fs"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/govue/operator"
)

// linkPage is a block with the three derived tokens: the mail link in a
// double quoted attribute, the phone link inside the PHONE line and the
// content responsible in a text node.
const linkPage = `<address>` +
	`<p><a href="__GOVUE_OPERATOR_EMAIL_HREF__">__GOVUE_OPERATOR_EMAIL__</a></p>` +
	`__GOVUE_OPERATOR_BEGIN_PHONE__<p><a href="__GOVUE_OPERATOR_PHONE_HREF__">__GOVUE_OPERATOR_PHONE__</a></p>__GOVUE_OPERATOR_END_PHONE__` +
	`<p>__GOVUE_OPERATOR_CONTENT_RESPONSIBLE_OR_NAME__</p>` +
	`</address>`

// hrefs are the values of the double quoted href attributes of a document.
var hrefs = regexp.MustCompile(`<a href="([^"]*)">`)

// attributeValues returns the href values of got and fails when a link does
// not close its attribute where the page does.
func attributeValues(t *testing.T, got string) []string {
	t.Helper()

	var values []string
	for _, m := range hrefs.FindAllStringSubmatch(got, -1) {
		if strings.ContainsAny(m[1], `"'<>`) {
			t.Errorf("an href value holds a quote or a bracket: %q", m[1])
		}
		if strings.Contains(entity.ReplaceAllString(m[1], ""), "&") {
			t.Errorf("an ampersand of an href starts no entity: %q", m[1])
		}
		values = append(values, html.UnescapeString(m[1]))
	}
	return values
}

func TestOperator_Fill_emailHref(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		email string
		want  string
	}{
		{name: "plain", email: "operator@example.com", want: "mailto:operator@example.com"},
		{name: "plus tag", email: "operator+imprint@example.com", want: "mailto:operator%2Bimprint@example.com"},
		{name: "quotes brackets ampersand", email: `a"b'c<d>&e@example.com`, want: "mailto:a%22b%27c%3Cd%3E%26e@example.com"},
		{name: "entity look alike", email: "a&amp;b&#34;@example.com", want: "mailto:a%26amp%3Bb%26%2334%3B@example.com"},
		{name: "javascript look alike", email: "javascript:alert(1)@example.com", want: "mailto:javascript%3Aalert%281%29@example.com"},
		{name: "query and fragment", email: "a?cc=x#y@example.com", want: "mailto:a%3Fcc%3Dx%23y@example.com"},
		{name: "non ascii", email: "jörg@example.com", want: "mailto:j%C3%B6rg@example.com"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			o := validOperator()
			o.Email = tt.email
			got := fillOne(t, o, linkPage)

			values := attributeValues(t, got)
			if len(values) != 1 || values[0] != tt.want {
				t.Fatalf("hrefs = %q, want [%q] in %s", values, tt.want, got)
			}
			if !strings.HasPrefix(values[0], "mailto:") {
				t.Errorf("the scheme changed: %q", values[0])
			}
			// The text node around the link stays well formed too.
			if strings.Count(got, "<a ") != 1 || strings.Count(got, "</a>") != 1 {
				t.Errorf("the markup changed: %s", got)
			}
		})
	}
}

func TestOperator_Fill_phoneHref(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		phone string
		want  string
	}{
		{name: "international", phone: "+49 30 1234-567", want: "tel:+49301234567"},
		{name: "brackets and slash", phone: "+49 (0) 30 / 1234", want: "tel:+490301234"},
		{name: "national", phone: "030 1234567", want: "tel:0301234567"},
		{name: "plus only leads", phone: "49+30 1234", want: "tel:49301234"},
		{name: "quotes brackets ampersand", phone: `+49 "1" <2> & '3'`, want: "tel:+49123"},
		{name: "javascript look alike", phone: "javascript:alert(1)", want: "tel:1"},
		{name: "non ascii digits ignored", phone: "+49 ١٢٣ 7", want: "tel:+497"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			o := validOperator()
			o.Phone = tt.phone
			got := fillOne(t, o, linkPage)

			values := attributeValues(t, got)
			if len(values) != 2 || values[1] != tt.want {
				t.Fatalf("hrefs = %q, want the second to be %q in %s", values, tt.want, got)
			}
			if strings.Count(got, "<a ") != 2 || strings.Count(got, "</a>") != 2 {
				t.Errorf("the markup changed: %s", got)
			}
		})
	}
}

func TestOperator_Fill_phoneHrefLineRemoved(t *testing.T) {
	t.Parallel()

	got := fillOne(t, validOperator(), linkPage)

	if strings.Contains(got, "tel:") || strings.Count(got, "<a ") != 1 {
		t.Errorf("the PHONE line is not removed with its link: %s", got)
	}
}

func TestOperator_Fill_contentResponsibleOrName(t *testing.T) {
	t.Parallel()

	const page = `<p>__GOVUE_OPERATOR_CONTENT_RESPONSIBLE_OR_NAME__</p>`
	hostileText := `<script>alert("x")</script> & O'Brien &amp; &#34;`

	tests := []struct {
		name        string
		responsible string
		opName      string
		want        string
	}{
		{name: "responsible set", responsible: "Jane Doe", opName: "Example Operator", want: "Jane Doe"},
		{name: "fallback to name", responsible: "", opName: "Example Operator", want: "Example Operator"},
		{name: "hostile responsible", responsible: hostileText, opName: "Example Operator", want: hostileText},
		{name: "hostile name as fallback", responsible: "", opName: hostileText, want: hostileText},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			o := validOperator()
			o.ContentResponsible = tt.responsible
			o.Name = tt.opName
			got := fillOne(t, o, page)

			if !strings.HasPrefix(got, "<p>") || !strings.HasSuffix(got, "</p>") || strings.Count(got, "<") != 2 {
				t.Fatalf("the text node is not well formed: %s", got)
			}
			if strings.Contains(entity.ReplaceAllString(got, ""), "&") {
				t.Errorf("an ampersand starts no entity: %s", got)
			}
			if read := html.UnescapeString(strings.TrimSuffix(strings.TrimPrefix(got, "<p>"), "</p>")); read != tt.want {
				t.Errorf("the text reads %q, want %q", read, tt.want)
			}
		})
	}
}

// TestOperator_Fill_derivedRefused pins each refusal of a derived token. An
// error names the rule and quotes no value.
func TestOperator_Fill_derivedRefused(t *testing.T) {
	t.Parallel()

	withPhone := func(v string) operator.Operator {
		o := validOperator()
		o.Phone = v
		o.Register = "Register Court 42"
		return o
	}
	const phoneLink = `<a href="__GOVUE_OPERATOR_PHONE_HREF__">x</a>`

	tests := []struct {
		name     string
		operator operator.Operator
		page     string
	}{
		{name: "phone without digit", operator: withPhone("call us"), page: `__GOVUE_OPERATOR_BEGIN_PHONE__` + phoneLink + `__GOVUE_OPERATOR_END_PHONE__`},
		{name: "phone with a plus only", operator: withPhone("+"), page: `__GOVUE_OPERATOR_BEGIN_PHONE__` + phoneLink + `__GOVUE_OPERATOR_END_PHONE__`},
		{name: "phone without digit outside the line", operator: withPhone("call us"), page: phoneLink},
		{name: "empty phone outside the line", operator: withPhone(""), page: phoneLink},
		{name: "empty phone in another line", operator: withPhone(""), page: `__GOVUE_OPERATOR_BEGIN_REGISTER__` + phoneLink + `__GOVUE_OPERATOR_END_REGISTER__`},
		{name: "empty phone in a dropped line", operator: func() operator.Operator { o := withPhone(""); o.Register = ""; return o }(), page: `__GOVUE_OPERATOR_BEGIN_REGISTER__` + phoneLink + `__GOVUE_OPERATOR_END_REGISTER__`},
		{name: "line of a derived token", operator: withPhone("+49 1"), page: `__GOVUE_OPERATOR_BEGIN_PHONE_HREF__x__GOVUE_OPERATOR_END_PHONE_HREF__`},
		{name: "line of the email link", operator: withPhone("+49 1"), page: `__GOVUE_OPERATOR_BEGIN_EMAIL_HREF__x__GOVUE_OPERATOR_END_EMAIL_HREF__`},
		{name: "derived name with a suffix", operator: withPhone("+49 1"), page: `__GOVUE_OPERATOR_EMAIL_HREF_X__`},
		{name: "derived name in lower case", operator: withPhone("+49 1"), page: `__GOVUE_OPERATOR_email_href__`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.operator.Fill(fstest.MapFS{"index.html": {Data: []byte(tt.page)}})
			if err == nil {
				t.Fatal("want an error")
			}
			if got != nil {
				t.Errorf("a refused build must not be returned")
			}
			for _, value := range []string{"call us", "+49", "Register Court", "Example Operator", "operator@example.com"} {
				if strings.Contains(err.Error(), value) {
					t.Errorf("error quotes a value: %v", err)
				}
			}
		})
	}
}

// TestOperator_Fill_derivedKeepsTheRest pins that a page without a derived
// token fills as before, whatever the phone holds, and that the meta tag path
// and the old tokens and lines give the same text next to the new tokens.
func TestOperator_Fill_derivedKeepsTheRest(t *testing.T) {
	t.Parallel()

	o := validOperator()
	o.Phone = "call us"

	// A phone with no digit is refused only where the link asks for it.
	if got := fillOne(t, o, fillPage); !strings.Contains(got, "<p>Phone: call us</p>") {
		t.Errorf("a page without the link token changed: %s", got)
	}

	both := `<!doctype html><head><meta name="site-operator" content="` + placeholder + `"></head><body>` + fillPage + `</body>`
	withLink := `<!doctype html><head><meta name="site-operator" content="` + placeholder + `"></head><body>` +
		strings.Replace(fillPage, `<p>__GOVUE_OPERATOR_EMAIL__</p>`, `<p><a href="__GOVUE_OPERATOR_EMAIL_HREF__">__GOVUE_OPERATOR_EMAIL__</a></p>`, 1) + `</body>`

	h := hostile()
	h.Phone = "+49 30 1"
	run := func(page string) string {
		injected, err := h.Inject(fstest.MapFS{"index.html": {Data: []byte(page)}}, placeholder)
		if err != nil {
			t.Fatalf("Inject: %v", err)
		}
		filled, err := h.Fill(injected)
		if err != nil {
			t.Fatalf("Fill: %v", err)
		}
		raw, err := fs.ReadFile(filled, "index.html")
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	plain, linked := run(both), run(withLink)

	if want := strings.Replace(plain, `<p>operator@example.com</p>`, `<p><a href="mailto:operator@example.com">operator@example.com</a></p>`, 1); linked != want {
		t.Errorf("the link changed more than its own element:\n%s\nwant\n%s", linked, want)
	}
	headPlain, _, _ := strings.Cut(plain, "<body>")
	headLinked, _, _ := strings.Cut(linked, "<body>")
	if headPlain != headLinked {
		t.Errorf("the meta path changed")
	}
}
