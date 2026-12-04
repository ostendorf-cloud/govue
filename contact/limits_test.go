// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package contact

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/mail"
)

// The defaults of this package are the defaults of the shared set.
func TestDefaultsAreTheSharedDefaults(t *testing.T) {
	t.Parallel()

	l := mail.DefaultLimits()
	if DefaultClientBurst != l.ClientRequests || DefaultClientPer != l.ClientWindow ||
		DefaultMailBurst != l.ProcessSendsPerHour || DefaultMailPer != time.Hour ||
		DefaultSendTimeout != l.SendTimeout {
		t.Errorf("package defaults differ from mail.DefaultLimits(): %+v", l)
	}
}

func TestLimits_clientRequests(t *testing.T) {
	t.Parallel()

	e := newEnv(t, func(c *Config) {
		c.Limiter = nil
		c.Limits = mail.Limits{ClientRequests: 2}
	})
	for i := range 2 {
		if w := e.post(t, map[string]any{"name": ""}); w.Code != http.StatusBadRequest {
			t.Fatalf("attempt %d = %d %s", i, w.Code, w.Body)
		}
	}
	if w := e.post(t, e.body(t)); w.Code != http.StatusTooManyRequests {
		t.Fatalf("third = %d %s", w.Code, w.Body)
	}
}

func TestLimits_processSends(t *testing.T) {
	t.Parallel()

	e := newEnv(t, func(c *Config) {
		c.MailLimiter = nil
		c.Limits = mail.Limits{ProcessSendsPerHour: 1}
	})
	if w := e.post(t, e.body(t)); w.Code != http.StatusOK {
		t.Fatalf("first = %d %s", w.Code, w.Body)
	}
	if w := e.post(t, e.body(t)); w.Code != http.StatusServiceUnavailable || code(t, w) != CodeMailLimit {
		t.Fatalf("second = %d %s", w.Code, w.Body)
	}
	if e.sender.count() != 1 {
		t.Fatalf("sent %d mails, want 1", e.sender.count())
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

	if w := first.post(t, first.body(t)); w.Code != http.StatusOK {
		t.Fatalf("first handler = %d %s", w.Code, w.Body)
	}
	if w := second.post(t, second.body(t)); w.Code != http.StatusServiceUnavailable || code(t, w) != CodeMailLimit {
		t.Fatalf("second handler = %d %s", w.Code, w.Body)
	}
	if second.sender.count() != 0 {
		t.Fatalf("the second handler sent %d mails, want 0", second.sender.count())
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

	if w := e.post(t, e.body(t)); w.Code != http.StatusServiceUnavailable || code(t, w) != CodeMailLimit {
		t.Fatalf("answer = %d %s", w.Code, w.Body)
	}
}

// An explicit limiter wins over Limits.
func TestLimits_explicitLimiterWins(t *testing.T) {
	t.Parallel()

	e := newEnv(t, func(c *Config) {
		c.Limits = mail.Limits{ProcessSendsPerHour: 1}
	})
	for i := range 2 {
		if w := e.post(t, e.body(t)); w.Code != http.StatusOK {
			t.Fatalf("send %d = %d %s", i, w.Code, w.Body)
		}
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

			var budget time.Duration
			e := newEnv(t, func(c *Config) {
				c.Sender = senderFunc(func(ctx context.Context, _ mail.Message) error {
					if d, ok := ctx.Deadline(); ok {
						budget = time.Until(d)
					}
					return nil
				})
				if tt.mod != nil {
					tt.mod(c)
				}
			})
			if w := e.post(t, e.body(t)); w.Code != http.StatusOK {
				t.Fatalf("answer = %d %s", w.Code, w.Body)
			}
			if budget <= tt.want-3*time.Second || budget > tt.want {
				t.Errorf("send budget = %v, want about %v", budget, tt.want)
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
		{"negative sends", mail.Limits{ProcessSendsPerHour: -1}},
		{"send timeout too long", mail.Limits{SendTimeout: time.Hour}},
		{"dial above send", mail.Limits{DialTimeout: 30 * time.Second}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &clock{t: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)}
			if _, err := New(Config{Limits: tt.limits, Now: c.now}); err == nil {
				t.Fatal("New accepted the limits")
			}
		})
	}
}
