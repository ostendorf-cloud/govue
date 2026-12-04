// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/contact"
	"github.com/ostendorf-cloud/govue/mail"
	"github.com/ostendorf-cloud/govue/pow"
)

// nullSender is a mail.Sender that sends nothing.
type nullSender struct{}

func (nullSender) Send(context.Context, mail.Message) error { return nil }

// submitContact solves one challenge of svc and posts a valid message to h.
func submitContact(t *testing.T, h *contact.Handler, svc *pow.Service, now *time.Time) *httptest.ResponseRecorder {
	t.Helper()

	c, err := svc.Create()
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(4 * time.Second)

	var solution pow.Solution
	for n := int64(0); n <= c.MaxNumber; n++ {
		if pow.Hash(c.Salt, n) == c.Challenge {
			solution = pow.Solution{Algorithm: c.Algorithm, Challenge: c.Challenge, Number: n, Salt: c.Salt, Signature: c.Signature}
			break
		}
	}
	if solution.Signature == "" {
		t.Fatal("no solution")
	}

	raw, err := json.Marshal(map[string]any{
		"name": "Ada Example", "email": "ada@example.net", "message": "A message of a visitor.", "pow": solution,
	})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/contact", bytes.NewReader(raw))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.RemoteAddr = "203.0.113.9:4000"
	w := httptest.NewRecorder()
	h.Submit().ServeHTTP(w, r)

	return w
}

// A contact form and the mail change of the account page built from one
// shared ceiling count their mails together, whichever sends first.
func TestSharedCeiling_acrossContactAndAccountPage(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name      string
		pageFirst bool
	}{
		{"page then contact", true},
		{"contact then page", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ceiling, err := mail.NewCeiling(mail.Limits{ProcessSendsPerHour: 1})
			if err != nil {
				t.Fatal(err)
			}
			fx := newMailFixture(t, wide, func(c *Config) { c.MailLimiter = ceiling })

			now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
			svc, err := pow.New(pow.Config{
				Audience: "example.test", Keys: [][]byte{bytes.Repeat([]byte{7}, 32)},
				MaxNumber: 300, Now: func() time.Time { return now },
			})
			if err != nil {
				t.Fatal(err)
			}
			form, err := contact.New(contact.Config{
				PoW: svc, Sender: nullSender{}, From: "Site <noreply@example.test>", To: []string{"owner@example.test"},
				MailLimiter: ceiling, Now: func() time.Time { return now },
			})
			if err != nil {
				t.Fatal(err)
			}

			sendPage := func() int {
				code := fx.email(fixPassword, fixNew).Code
				fx.wait()

				return code
			}
			sendContact := func() int { return submitContact(t, form, svc, &now).Code }

			first, second := sendContact, sendPage
			wantSecond := http.StatusTooManyRequests
			if tt.pageFirst {
				first, second = sendPage, sendContact
				wantSecond = http.StatusServiceUnavailable
			}

			if got := first(); got != http.StatusOK && got != http.StatusAccepted {
				t.Fatalf("first flow answered %d, want a success", got)
			}
			if got := second(); got != wantSecond {
				t.Fatalf("second flow answered %d, want %d: the ceiling is not shared", got, wantSecond)
			}
		})
	}
}
