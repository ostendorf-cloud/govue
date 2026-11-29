// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mail

import (
	"strings"
	"testing"
	"time"
)

func TestMailboxKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		// The one documented provider.
		{"gmail plain", "ada@gmail.com", "ada@gmail.com"},
		{"gmail upper case", "ADA@GMAIL.COM", "ada@gmail.com"},
		{"gmail mixed case domain", "ada@GMail.Com", "ada@gmail.com"},
		{"gmail dots", "a.d.a@gmail.com", "ada@gmail.com"},
		{"gmail plus tag", "ada+news@gmail.com", "ada@gmail.com"},
		{"gmail dots and plus tag", "A.da+News@gmail.com", "ada@gmail.com"},
		{"gmail dot after the tag is part of the tag", "ada+a.b@gmail.com", "ada@gmail.com"},
		{"gmail second plus", "a+b+c@gmail.com", "a@gmail.com"},
		{"gmail empty tag", "ada+@gmail.com", "ada@gmail.com"},
		{"gmail dot before plus", "ada.+x@gmail.com", "ada@gmail.com"},
		{"gmail leading plus keeps the tag", "+tag@gmail.com", "+tag@gmail.com"},
		{"gmail leading plus loses the dots", "+a.b@gmail.com", "+ab@gmail.com"},
		{"gmail dots only", "...@gmail.com", "...@gmail.com"},
		{"gmail dot then plus only", ".+x@gmail.com", ".+x@gmail.com"},

		// Every other domain keeps its local part, apart from case.
		{"unknown domain plain", "ada@example.org", "ada@example.org"},
		{"unknown domain dots", "a.d.a@example.org", "a.d.a@example.org"},
		{"unknown domain plus tag", "ada+news@example.org", "ada+news@example.org"},
		{"unknown domain case", "Ada.Lovelace+News@Example.ORG", "ada.lovelace+news@example.org"},
		{"googlemail is not folded", "a.da+x@googlemail.com", "a.da+x@googlemail.com"},
		{"subdomain of gmail", "a.da+x@mail.gmail.com", "a.da+x@mail.gmail.com"},
		{"gmail as a suffix", "a.da+x@notgmail.com", "a.da+x@notgmail.com"},
		{"gmail as a prefix", "a.da+x@gmail.com.example", "a.da+x@gmail.com.example"},
		{"gmail in the local part", "gmail.com@example.org", "gmail.com@example.org"},

		// Internationalised input is lowered and never folded off the list.
		{"gmail non ASCII local part", "Jörg.Müller+x@gmail.com", "jörgmüller@gmail.com"},
		{"gmail dotted capital I", "İ.a@gmail.com", "ia@gmail.com"},
		{"non ASCII domain", "Jörg.Müller+x@Bücher.example", "jörg.müller+x@bücher.example"},
		{"full width domain is not gmail", "a.da@ｇｍａｉｌ.com", "a.da@ｇｍａｉｌ.com"},
		{"punycode domain", "A.B@xn--bcher-kva.example", "a.b@xn--bcher-kva.example"},

		// Input that is no bare mailbox is lowered and left alone.
		{"empty", "", ""},
		{"no at sign", "Ada.Lovelace", "ada.lovelace"},
		{"no local part", "@Gmail.com", "@gmail.com"},
		{"no domain", "A.da@", "a.da@"},
		{"two at signs, domain after the last", "a.b@c@Gmail.com", "ab@c@gmail.com"},
		{"two at signs, other domain", "a.b@c.d@example.org", "a.b@c.d@example.org"},
		{"display name form", "Ada <a.da@gmail.com>", "ada <a.da@gmail.com>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := MailboxKey(tt.input); got != tt.want {
				t.Errorf("MailboxKey(%q) = %q, want %q", tt.input, got, tt.want)
			}
			if again := MailboxKey(tt.want); again != tt.want {
				t.Errorf("MailboxKey(%q) = %q, want a stable key", tt.want, again)
			}
		})
	}
}

func TestMailboxKey_OneKeyPerMailbox(t *testing.T) {
	t.Parallel()

	groups := []struct {
		name     string
		variants []string
	}{
		{"gmail", []string{
			"ada.lovelace@gmail.com",
			"adalovelace@gmail.com",
			"Ada.Lovelace@Gmail.com",
			"a.d.a.l.o.v.e.l.a.c.e+list@gmail.com",
			"adalovelace+1@GMAIL.COM",
		}},
		{"other provider", []string{
			"ada@example.org",
			"ADA@Example.org",
		}},
	}
	for _, g := range groups {
		t.Run(g.name, func(t *testing.T) {
			t.Parallel()

			want := MailboxKey(g.variants[0])
			for _, v := range g.variants[1:] {
				if got := MailboxKey(v); got != want {
					t.Errorf("MailboxKey(%q) = %q, want %q", v, got, want)
				}
			}
		})
	}
}

func TestMailboxKey_DistinctMailboxes(t *testing.T) {
	t.Parallel()

	pairs := [][2]string{
		{"a.da@example.org", "ada@example.org"},
		{"ada+1@example.org", "ada@example.org"},
		{"ada@gmail.com", "ada@example.org"},
		{"ada@gmail.com", "adb@gmail.com"},
		{"ada@gmail.com", "ada@googlemail.com"},
	}
	for _, p := range pairs {
		if a, b := MailboxKey(p[0]), MailboxKey(p[1]); a == b {
			t.Errorf("MailboxKey(%q) = MailboxKey(%q) = %q, want two keys", p[0], p[1], a)
		}
	}
}

// TestBuildKeepsTheAddress pins that the fold is a key only: the message goes
// to the address as given, in the header and in the envelope.
func TestBuildKeepsTheAddress(t *testing.T) {
	t.Parallel()

	const visitor = "A.da+News@Gmail.com"
	m := validMessage()
	m.To = []string{visitor}
	m.ReplyTo = visitor
	b, err := build(m, time.Now(), strings.NewReader(strings.Repeat("x", 16)))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.rcpts) != 1 || b.rcpts[0] != visitor {
		t.Errorf("envelope = %q, want %q", b.rcpts, visitor)
	}
	if !strings.Contains(string(b.data), "To: <"+visitor+">\r\n") {
		t.Errorf("To header does not hold %q in %q", visitor, b.data)
	}
	if !strings.Contains(string(b.data), "Reply-To: <"+visitor+">\r\n") {
		t.Errorf("Reply-To header does not hold %q in %q", visitor, b.data)
	}
}
