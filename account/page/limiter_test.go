// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// recorder is a [slog.Handler] that keeps the records it gets.
type recorder struct {
	mu      sync.Mutex
	records []slog.Record
}

func (r *recorder) Enabled(context.Context, slog.Level) bool { return true }

func (r *recorder) Handle(_ context.Context, rec slog.Record) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records = append(r.records, rec)

	return nil
}

func (r *recorder) WithAttrs([]slog.Attr) slog.Handler { return r }

func (r *recorder) WithGroup(string) slog.Handler { return r }

func (r *recorder) warnings() []slog.Record {
	r.mu.Lock()
	defer r.mu.Unlock()

	var out []slog.Record
	for _, rec := range r.records {
		if rec.Level == slog.LevelWarn {
			out = append(out, rec)
		}
	}

	return out
}

func TestDefaultAccountLimiter(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	l := DefaultAccountLimiter()
	now := start
	l.Now = func() time.Time { return now }

	const key = "account-key"

	for i := range 5 {
		if allowed, _ := l.Take(key); !allowed {
			t.Fatalf("take %d refused, want a burst of five", i+1)
		}
	}
	if allowed, wait := l.Take(key); allowed || wait <= 0 {
		t.Fatalf("sixth take = %v, wait %v, want a refusal with a wait", allowed, wait)
	}

	// One token comes back after a fifth of the period.
	now = start.Add(3*time.Minute + time.Second)
	if allowed, _ := l.Take(key); !allowed {
		t.Error("take after three minutes refused, want one refilled token")
	}
	if allowed, _ := l.Take(key); allowed {
		t.Error("second take after three minutes allowed, want one token only")
	}

	// A full period fills the bucket again, and not beyond the burst.
	now = now.Add(time.Hour)
	for i := range 5 {
		if allowed, _ := l.Take(key); !allowed {
			t.Fatalf("take %d after an hour refused", i+1)
		}
	}
	if allowed, _ := l.Take(key); allowed {
		t.Error("sixth take after an hour allowed, want the burst to cap at five")
	}

	if a, b := DefaultAccountLimiter(), DefaultAccountLimiter(); a == b {
		t.Error("two calls returned one limiter, want a new one each time")
	}
}

func TestDefaultMailLimiters(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		build func() *ratelimit.Limiter
		burst int
		keys  int
	}{
		{"global ceiling", DefaultMailLimiter, 50, 1},
		{"per mailbox", DefaultMailboxLimiter, 3, 5},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			start := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
			l := tt.build()
			now := start
			l.Now = func() time.Time { return now }

			for i := range tt.burst {
				if allowed, _ := l.Take("k"); !allowed {
					t.Fatalf("take %d refused, want a burst of %d", i+1, tt.burst)
				}
			}

			if allowed, wait := l.Take("k"); allowed || wait <= 0 {
				t.Fatalf("take %d = %v, wait %v, want a refusal with a wait", tt.burst+1, allowed, wait)
			}

			// One hour fills the bucket again and not beyond the burst.
			now = start.Add(time.Hour)

			for i := range tt.burst {
				if allowed, _ := l.Take("k"); !allowed {
					t.Fatalf("take %d after an hour refused", i+1)
				}
			}

			if allowed, _ := l.Take("k"); allowed {
				t.Errorf("take %d after an hour allowed, want the burst to cap at %d", tt.burst+1, tt.burst)
			}

			if a, b := tt.build(), tt.build(); a == b {
				t.Error("two calls returned one limiter, want a new one each time")
			}
		})
	}
}

// New builds the defaults for a nil limiter and keeps the ones it is given.
func TestNewDefaultsTheMailLimiters(t *testing.T) {
	t.Parallel()

	own := ratelimit.New(7, time.Minute, 3)

	fx := newMailFixture(t)
	if fx.h.mailLimiter == nil || fx.h.mailboxLimiter == nil {
		t.Fatal("a nil mail limiter was not replaced by a default")
	}

	fx = newMailFixture(t, func(c *Config) { c.MailLimiter = own; c.MailboxLimiter = own })
	if fx.h.mailLimiter != own || fx.h.mailboxLimiter != own {
		t.Error("New replaced a mail limiter it was given")
	}
}

// TestDefaultAccountLimiterKeepsAccountsApart pins the key bound: a take on
// one account must not evict a spent account and hand it a fresh budget.
func TestDefaultAccountLimiterKeepsAccountsApart(t *testing.T) {
	t.Parallel()

	l := DefaultAccountLimiter()
	l.Now = func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) }

	for range 5 {
		l.Take("account-a")
	}
	if allowed, _ := l.Take("account-a"); allowed {
		t.Fatal("sixth take on account a allowed, want a spent budget")
	}

	if allowed, _ := l.Take("account-b"); !allowed {
		t.Fatal("first take on account b refused, want a fresh budget")
	}

	if allowed, _ := l.Take("account-a"); allowed {
		t.Error("account a allowed after a take on account b, want it still refused")
	}
}

func TestNewWarnsAboutAPrivateLimiter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		password bool
		email    bool
		limiter  *ratelimit.Limiter
		want     int
	}{
		{"form on, no limiter", true, false, nil, 1},
		{"form on, a limiter", true, false, ratelimit.New(5, time.Minute, 10), 0},
		{"form off, no limiter", false, false, nil, 0},
		{"form off, a limiter", false, false, ratelimit.New(5, time.Minute, 10), 0},
		{"mail change on, no limiter", false, true, nil, 1},
		{"mail change on, a limiter", false, true, ratelimit.New(5, time.Minute, 10), 0},
		{"both on, no limiter", true, true, nil, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := &recorder{}
			cfg := baseConfig(t, session{})
			cfg.Password = tt.password
			if tt.email {
				withMailChange(t)(&cfg)
			}
			cfg.AccountLimiter = tt.limiter
			cfg.Logger = slog.New(rec)

			h, err := New(cfg)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if h.limiter == nil {
				t.Fatal("handlers hold no limiter")
			}
			if tt.limiter != nil && h.limiter != tt.limiter {
				t.Error("handlers replaced the limiter they were given")
			}

			if got := len(rec.warnings()); got != tt.want {
				t.Errorf("New logged %d warnings, want %d", got, tt.want)
			}
		})
	}
}

func TestNewTakesANilLogger(t *testing.T) {
	t.Parallel()

	cfg := baseConfig(t, session{})
	cfg.Password = true
	cfg.Logger = nil

	// The warning of a private limiter goes to a logger that discards.
	if _, err := New(cfg); err != nil {
		t.Fatalf("New: %v", err)
	}
}

// signupAccount creates an account with a real password through the service.
func signupAccount(t *testing.T, svc *account.Service, login, password string) account.Identity {
	t.Helper()

	id, _, err := svc.SignUp(t.Context(), login, password)
	if err != nil {
		t.Fatalf("SignUp: %v", err)
	}

	return id
}

// wrongPassword posts a wrong current password to the password change.
func wrongPassword(t *testing.T, h http.Handler) *httptest.ResponseRecorder {
	t.Helper()

	body := `{"current_password":"fake-wrong-password-1","new_password":"fake-new-password-123"}`
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/password", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")

	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	return w
}

// A wrong password on the password change spends the budget that the page
// reads, when both hold the one limiter value.
func TestSharedLimiterCountsAWrongPassword(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		shared bool
	}{
		{"one limiter value for both", true},
		{"a limiter of its own for each", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, _ := newAccounts(t)
			id := signupAccount(t, svc, fixLogin, "fake-handler-password-one")
			sess := session{id: id, ok: true}

			accountLimiter := ratelimit.New(1, time.Hour, 10)
			pageLimiter := accountLimiter
			if !tt.shared {
				pageLimiter = ratelimit.New(1, time.Hour, 10)
			}

			pw, err := account.NewHandlers(account.HandlerConfig{
				Service:         svc,
				StartSession:    func(context.Context, http.ResponseWriter, *http.Request, account.Identity) error { return nil },
				EndSession:      func(context.Context, http.ResponseWriter, *http.Request) error { return nil },
				CurrentIdentity: sess.current,
				AccountLimiter:  accountLimiter,
			})
			if err != nil {
				t.Fatalf("account.NewHandlers: %v", err)
			}

			cfg := baseConfig(t, sess)
			cfg.Accounts = svc
			cfg.Password = true
			cfg.AccountLimiter = pageLimiter
			pg, err := New(cfg)
			if err != nil {
				t.Fatalf("New: %v", err)
			}

			key := account.WrongPasswordKey(id.ID)
			if allowed, _ := pg.limiter.Peek(key); !allowed {
				t.Fatal("the budget is spent before any attempt")
			}

			if w := wrongPassword(t, pw.ChangePassword()); w.Code != http.StatusForbidden {
				t.Fatalf("first wrong password = %d %s, want 403", w.Code, w.Body.String())
			}

			allowed, _ := pg.limiter.Peek(key)
			if allowed == tt.shared {
				t.Errorf("page budget allowed = %v after a wrong password, want %v", allowed, !tt.shared)
			}

			// The password route itself refuses at once on a spent budget.
			if w := wrongPassword(t, pw.ChangePassword()); w.Code != http.StatusTooManyRequests {
				t.Errorf("second wrong password = %d, want 429", w.Code)
			}
		})
	}
}
