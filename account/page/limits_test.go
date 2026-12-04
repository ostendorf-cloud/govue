// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/mail"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// The default limiters are built from the shared defaults.
func TestDefaultLimitersAreTheSharedDefaults(t *testing.T) {
	t.Parallel()

	l := mail.DefaultLimits()
	if mailLimiterBurst != l.ProcessSendsPerHour || mailboxLimiterBurst != l.AddressSends {
		t.Errorf("limiter bursts %d and %d differ from mail.DefaultLimits() %+v",
			mailLimiterBurst, mailboxLimiterBurst, l)
	}
}

// takes counts how many takes of key a limiter allows before it refuses.
func takes(l *ratelimit.Limiter, key string) int {
	n := 0
	for n < 1000 {
		if allowed, _ := l.Take(key); !allowed {
			break
		}
		n++
	}

	return n
}

func TestNew_limitsSetTheMailLimiters(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		limits      mail.Limits
		wantCeiling int
		wantMailbox int
	}{
		{"zero is the defaults", mail.Limits{}, mail.DefaultProcessSendsPerHour, mail.DefaultAddressSends},
		{"override", mail.Limits{ProcessSendsPerHour: 4, AddressSends: 2}, 4, 2},
		{"one field", mail.Limits{AddressSends: 1}, mail.DefaultProcessSendsPerHour, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fx := newMailFixture(t, func(c *Config) { c.Limits = tt.limits })

			if got := takes(fx.h.mailLimiter, mailCeilingKey); got != tt.wantCeiling {
				t.Errorf("ceiling allows %d mails, want %d", got, tt.wantCeiling)
			}
			if got := takes(fx.h.mailboxLimiter, "mailbox"); got != tt.wantMailbox {
				t.Errorf("one mailbox gets %d mails, want %d", got, tt.wantMailbox)
			}
		})
	}
}

// A limiter in the Config wins over Limits.
func TestNew_explicitMailLimiterWinsOverLimits(t *testing.T) {
	t.Parallel()

	fx := newMailFixture(t, func(c *Config) {
		c.Limits = mail.Limits{ProcessSendsPerHour: 1, AddressSends: 1}
		c.MailLimiter = ratelimit.New(6, time.Hour, 1)
		c.MailboxLimiter = ratelimit.New(7, time.Hour, 10)
	})

	if got := takes(fx.h.mailLimiter, mailCeilingKey); got != 6 {
		t.Errorf("ceiling allows %d mails, want 6", got)
	}
	if got := takes(fx.h.mailboxLimiter, "mailbox"); got != 7 {
		t.Errorf("one mailbox gets %d mails, want 7", got)
	}
}

// deadlineSender records the time left of the context it is called with.
type deadlineSender struct {
	left chan time.Duration
}

func (s deadlineSender) Send(ctx context.Context, _ mail.Message) error {
	if d, ok := ctx.Deadline(); ok {
		s.left <- time.Until(d)
	} else {
		s.left <- -1
	}

	return nil
}

func TestNew_limitsSetTheSendTimeout(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		limits mail.Limits
		want   time.Duration
	}{
		{"default", mail.Limits{}, mail.DefaultSendTimeout},
		{"override", mail.Limits{SendTimeout: 25 * time.Second}, 25 * time.Second},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			sender := deadlineSender{left: make(chan time.Duration, 1)}
			fx := newMailFixture(t, func(c *Config) {
				c.Limits = tt.limits
				c.Sender = sender
			})

			err := fx.h.deliver(context.Background(), "ada@example.test", func() mail.Message {
				return mail.Message{Subject: "s", Body: "b"}
			})
			if err != nil {
				t.Fatalf("deliver: %v", err)
			}

			left := <-sender.left
			if left <= tt.want-3*time.Second || left > tt.want {
				t.Errorf("send context has %v left, want about %v", left, tt.want)
			}
		})
	}
}
