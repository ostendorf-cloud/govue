// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package optin

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/mail"
)

// senderFunc is a mail.Sender that runs a function.
type senderFunc func(context.Context, mail.Message) error

func (f senderFunc) Send(ctx context.Context, m mail.Message) error { return f(ctx, m) }

// The defaults of this package are the defaults of the shared set.
func TestDefaultsAreTheSharedDefaults(t *testing.T) {
	t.Parallel()

	l := mail.DefaultLimits()
	if DefaultMaxSendsPerAddress != l.AddressSends || DefaultClientBurst != l.ClientRequests ||
		DefaultClientPer != l.ClientWindow || DefaultMailBurst != l.ProcessSendsPerHour ||
		DefaultMailPer != time.Hour || DefaultSendTimeout != l.SendTimeout {
		t.Errorf("package defaults differ from mail.DefaultLimits(): %+v", l)
	}
}

// Limits.AddressSends is the cap of one mailbox, and the mailbox is the one
// of mail.MailboxKey: the spellings of one Gmail inbox share it.
func TestLimits_addressSendsCountTheMailbox(t *testing.T) {
	t.Parallel()

	e := newEnv(t, func(c *Config) { c.Limits = mail.Limits{AddressSends: 2} })
	for _, address := range []string{
		"ada.quillfeather@gmail.com",
		"adaquillfeather+a@gmail.com",
		"ADAQUILLFEATHER+b@gmail.com",
		"a.d.a.quillfeather@gmail.com",
	} {
		e.clock.advance(DefaultResendInterval)
		if w := e.request(t, address); w.Code != http.StatusOK {
			t.Fatalf("%s: status %d", address, w.Code)
		}
	}
	if got := len(e.sender.messages()); got != 2 {
		t.Fatalf("%d mails to one mailbox, want 2", got)
	}
}

// A provider off the fold list is not folded, so each spelling has a budget.
func TestLimits_addressSendsDoNotFoldUnlistedProviders(t *testing.T) {
	t.Parallel()

	e := newEnv(t, func(c *Config) { c.Limits = mail.Limits{AddressSends: 1} })
	for _, address := range []string{"ada.quill@example.org", "adaquill@example.org", "adaquill+a@example.org"} {
		e.clock.advance(DefaultResendInterval)
		if w := e.request(t, address); w.Code != http.StatusOK {
			t.Fatalf("%s: status %d", address, w.Code)
		}
	}
	if got := len(e.sender.messages()); got != 3 {
		t.Fatalf("%d mails, want 3, one per spelling", got)
	}
}

func TestLimits_maxSendsPerAddressWins(t *testing.T) {
	t.Parallel()

	e := newEnv(t, func(c *Config) {
		c.Limits = mail.Limits{AddressSends: 1}
		c.MaxSendsPerAddress = 2
	})
	for range 3 {
		e.clock.advance(DefaultResendInterval)
		e.request(t, visitor)
	}
	if got := len(e.sender.messages()); got != 2 {
		t.Fatalf("%d mails, want 2", got)
	}
}

func TestLimits_processSends(t *testing.T) {
	t.Parallel()

	e := newEnv(t, func(c *Config) {
		c.MailLimiter = nil
		c.Limits = mail.Limits{ProcessSendsPerHour: 1}
	})
	if w := e.request(t, visitor); w.Code != http.StatusOK {
		t.Fatalf("first: %d %s", w.Code, w.Body)
	}
	if w := e.request(t, other); w.Code != http.StatusServiceUnavailable || errCode(t, w) != CodeMailLimit {
		t.Fatalf("second: %d %s", w.Code, w.Body)
	}
}

// Two handlers built with one shared ceiling count their mails together.
func TestLimits_sharedCeiling(t *testing.T) {
	t.Parallel()

	ceiling, err := mail.NewCeiling(mail.Limits{ProcessSendsPerHour: 1})
	if err != nil {
		t.Fatal(err)
	}
	share := func(c *Config) { c.MailLimiter = ceiling }
	first, second := newEnv(t, share), newEnv(t, share)

	if w := first.request(t, visitor); w.Code != http.StatusOK {
		t.Fatalf("first handler: %d %s", w.Code, w.Body)
	}
	if w := second.request(t, other); w.Code != http.StatusServiceUnavailable || errCode(t, w) != CodeMailLimit {
		t.Fatalf("second handler: %d %s", w.Code, w.Body)
	}
	if got := len(second.sender.messages()); got != 0 {
		t.Fatalf("the second handler sent %d mails, want 0", got)
	}
}

// The handler counts under mail.CeilingKey, the key every flow shares.
func TestLimits_ceilingKey(t *testing.T) {
	t.Parallel()

	ceiling, err := mail.NewCeiling(mail.Limits{ProcessSendsPerHour: 1})
	if err != nil {
		t.Fatal(err)
	}
	ceiling.Take(mail.CeilingKey)
	e := newEnv(t, func(c *Config) { c.MailLimiter = ceiling })

	if w := e.request(t, visitor); w.Code != http.StatusServiceUnavailable || errCode(t, w) != CodeMailLimit {
		t.Fatalf("answer: %d %s", w.Code, w.Body)
	}
}

func TestLimits_clientRequests(t *testing.T) {
	t.Parallel()

	e := newEnv(t, func(c *Config) {
		c.Limiter = nil
		c.Limits = mail.Limits{ClientRequests: 1}
	})
	if w := e.request(t, visitor); w.Code != http.StatusOK {
		t.Fatalf("first: %d %s", w.Code, w.Body)
	}
	if w := e.request(t, other); w.Code != http.StatusTooManyRequests {
		t.Fatalf("second: %d %s", w.Code, w.Body)
	}
}

func TestLimits_sendTimeout(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		mod  func(*Config)
		want time.Duration
	}{
		{"default", nil, DefaultSendTimeout},
		{"from limits", func(c *Config) { c.Limits = mail.Limits{SendTimeout: 20 * time.Second} }, 20 * time.Second},
		{"field wins", func(c *Config) {
			c.Limits = mail.Limits{SendTimeout: 20 * time.Second}
			c.SendTimeout = 7 * time.Second
		}, 7 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			budget := make(chan time.Duration, 1)
			e := newEnv(t, func(c *Config) {
				c.Sender = senderFunc(func(ctx context.Context, _ mail.Message) error {
					if d, ok := ctx.Deadline(); ok {
						budget <- time.Until(d)
					}
					return nil
				})
				if tt.mod != nil {
					tt.mod(c)
				}
			})
			if w := e.request(t, visitor); w.Code != http.StatusOK {
				t.Fatalf("answer = %d %s", w.Code, w.Body)
			}
			select {
			case got := <-budget:
				if got <= tt.want-3*time.Second || got > tt.want {
					t.Errorf("send budget = %v, want about %v", got, tt.want)
				}
			default:
				t.Fatal("the sender saw no deadline")
			}
		})
	}
}

func TestNew_refusesLimitsOutOfRange(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		limits mail.Limits
	}{
		{"negative sends", mail.Limits{AddressSends: -1}},
		{"too many sends", mail.Limits{AddressSends: 101}},
		{"send timeout too long", mail.Limits{SendTimeout: time.Hour}},
		{"dial above send", mail.Limits{DialTimeout: 30 * time.Second}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := &env{}
			e.clock = &clock{t: time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)}
			e.store = NewMemoryStore(0)
			e.sender = &fakeSender{}
			cfg := baseConfig(e)
			cfg.Limits = tt.limits
			if _, err := New(cfg); err == nil {
				t.Fatal("New accepted the limits")
			}
		})
	}
}
