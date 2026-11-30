// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/mail"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// secretText is an error text that holds an address. No log line may show it.
const secretText = "relay refused carol-private@example.net"

// secretError carries secretText the way a custom Sender or callback might.
type secretError struct{}

func (secretError) Error() string { return secretText }

// setPut makes the next Put of the pending store fail.
func (fx *mailFixture) setPut(err error) {
	fx.pending.mu.Lock()
	defer fx.pending.mu.Unlock()
	fx.pending.put = err
}

func (fx *mailFixture) setTake(err error) {
	fx.pending.mu.Lock()
	defer fx.pending.mu.Unlock()
	fx.pending.take = err
}

func (fx *mailFixture) setDrop(err error) {
	fx.pending.mu.Lock()
	defer fx.pending.mu.Unlock()
	fx.pending.drop = err
}

// drain empties the bucket of key.
func drain(l *ratelimit.Limiter, key string) {
	for {
		if ok, _ := l.Take(key); !ok {
			return
		}
	}
}

// noSideEffect fails the test when the request left a mail, a pending change
// or a lookup behind.
func (fx *mailFixture) noSideEffect() {
	fx.t.Helper()
	fx.wait()

	if n := len(fx.sender.messages()); n != 0 {
		fx.t.Errorf("%d mails were sent, want none", n)
	}

	if n := fx.memory.len(); n != 0 {
		fx.t.Errorf("%d pending changes were stored, want none", n)
	}
}

func TestEmail_RefusalsLeaveNothingBehind(t *testing.T) {
	t.Parallel()

	good := map[string]string{"current_password": fixPassword, "new_email": fixNew}

	tests := []struct {
		name     string
		do       func(fx *mailFixture) *httptest.ResponseRecorder
		change   []func(*Config)
		wantCode int
		wantErr  string
	}{
		{
			name: "wrong method",
			do: func(fx *mailFixture) *httptest.ResponseRecorder {
				r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/email", nil)
				w := httptest.NewRecorder()
				fx.h.Email().ServeHTTP(w, r)

				return w
			},
			wantCode: http.StatusMethodNotAllowed,
			wantErr:  "method_not_allowed",
		},
		{
			name: "cross origin",
			do: func(fx *mailFixture) *httptest.ResponseRecorder {
				return post(fx.h.Email(), good, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") })
			},
			wantCode: http.StatusForbidden,
			wantErr:  api.CodePermissionDenied,
		},
		{
			name: "wrong content type",
			do: func(fx *mailFixture) *httptest.ResponseRecorder {
				return post(fx.h.Email(), good, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") })
			},
			wantCode: http.StatusUnsupportedMediaType,
			wantErr:  api.CodeUnsupportedMediaType,
		},
		{
			name: "unknown field",
			do: func(fx *mailFixture) *httptest.ResponseRecorder {
				return post(fx.h.Email(), `{"current_password":"x","new_email":"a@example.net","extra":1}`)
			},
			wantCode: http.StatusBadRequest,
			wantErr:  api.CodeInvalidArgument,
		},
		{
			name: "second json value",
			do: func(fx *mailFixture) *httptest.ResponseRecorder {
				return post(fx.h.Email(), `{"current_password":"x","new_email":"a@example.net"}{}`)
			},
			wantCode: http.StatusBadRequest,
			wantErr:  api.CodeInvalidArgument,
		},
		{
			name: "no session",
			change: []func(*Config){func(c *Config) {
				c.CurrentIdentity = func(*http.Request) (account.Identity, bool, error) { return account.Identity{}, false, nil }
			}},
			do:       func(fx *mailFixture) *httptest.ResponseRecorder { return fx.email(fixPassword, fixNew) },
			wantCode: http.StatusUnauthorized,
			wantErr:  api.CodeUnauthenticated,
		},
		{
			name: "session store down",
			change: []func(*Config){func(c *Config) {
				c.CurrentIdentity = func(*http.Request) (account.Identity, bool, error) {
					return account.Identity{}, false, errors.New("down")
				}
			}},
			do:       func(fx *mailFixture) *httptest.ResponseRecorder { return fx.email(fixPassword, fixNew) },
			wantCode: http.StatusServiceUnavailable,
			wantErr:  api.CodeInternal, // a 5xx collapses to the opaque body
		},
		{
			name: "wrong password",
			do:   func(fx *mailFixture) *httptest.ResponseRecorder { return fx.email(fixWrong, fixNew) },

			wantCode: http.StatusForbidden,
			wantErr:  account.CodeInvalidCredentials,
		},
		{
			name: "wrong password budget spent",
			do: func(fx *mailFixture) *httptest.ResponseRecorder {
				drain(fx.h.limiter, account.WrongPasswordKey(fx.id.ID))

				return fx.email(fixPassword, fixNew)
			},
			wantCode: http.StatusTooManyRequests,
			wantErr:  api.CodeTooManyRequests,
		},
		{
			name: "mail request budget spent",
			do: func(fx *mailFixture) *httptest.ResponseRecorder {
				drain(fx.h.limiter, mailRequestKey(fx.id.ID))

				return fx.email(fixPassword, fixNew)
			},
			wantCode: http.StatusTooManyRequests,
			wantErr:  api.CodeTooManyRequests,
		},
		{
			name:     "empty address",
			do:       func(fx *mailFixture) *httptest.ResponseRecorder { return fx.email(fixPassword, "") },
			wantCode: http.StatusBadRequest,
			wantErr:  api.CodeInvalidArgument,
		},
		{
			name:     "bad address",
			do:       func(fx *mailFixture) *httptest.ResponseRecorder { return fx.email(fixPassword, "not-an-address") },
			wantCode: http.StatusBadRequest,
			wantErr:  api.CodeInvalidArgument,
		},
		{
			name: "global ceiling spent",
			change: []func(*Config){func(c *Config) {
				c.MailLimiter = ratelimit.New(1, time.Hour, 1)
				drain(c.MailLimiter, mailCeilingKey)
			}},
			do:       func(fx *mailFixture) *httptest.ResponseRecorder { return fx.email(fixPassword, fixNew) },
			wantCode: http.StatusTooManyRequests,
			wantErr:  api.CodeTooManyRequests,
		},
		{
			name: "login lookup fails",
			do: func(fx *mailFixture) *httptest.ResponseRecorder {
				fx.store.takenErr = errors.New("db down")

				return fx.email(fixPassword, fixNew)
			},
			wantCode: http.StatusInternalServerError,
			wantErr:  api.CodeInternal,
		},
		{
			name: "pending store put fails",
			do: func(fx *mailFixture) *httptest.ResponseRecorder {
				fx.setPut(errors.New("db down"))

				return fx.email(fixPassword, fixNew)
			},
			wantCode: http.StatusInternalServerError,
			wantErr:  api.CodeInternal,
		},
		{
			name: "pending store drop fails",
			do: func(fx *mailFixture) *httptest.ResponseRecorder {
				fx.store.taken[fixTaken] = true
				fx.setDrop(errors.New("db down"))

				return fx.email(fixPassword, fixTaken)
			},
			wantCode: http.StatusInternalServerError,
			wantErr:  api.CodeInternal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fx := newMailFixture(t, append([]func(*Config){wide}, tt.change...)...)

			w := tt.do(fx)
			if w.Code != tt.wantCode || code(t, w) != tt.wantErr {
				t.Fatalf("answer = %d %q (%s), want %d %q", w.Code, code(t, w), w.Body.String(), tt.wantCode, tt.wantErr)
			}

			fx.noSideEffect()
			fx.notLogged(fixPassword, fixWrong)
		})
	}
}

func TestEmail_TooManyRequestsCarriesRetryAfter(t *testing.T) {
	t.Parallel()

	fx := newMailFixture(t, wide, func(c *Config) {
		c.MailLimiter = ratelimit.New(1, time.Hour, 1)
		drain(c.MailLimiter, mailCeilingKey)
	})

	w := fx.email(fixPassword, fixNew)

	seconds, err := strconv.Atoi(w.Header().Get("Retry-After"))
	if w.Code != http.StatusTooManyRequests || err != nil || seconds <= 0 {
		t.Fatalf("answer = %d with Retry-After %q, want 429 and a positive number", w.Code, w.Header().Get("Retry-After"))
	}
}

func TestEmail_AddressDetails(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", DetailRequired},
		{"too long", strings.Repeat("a", 250) + "@example.net", DetailTooLong},
		{"non ascii", "bö@example.net", DetailNonASCII},
		{"control character", "bob@example.net\n", DetailInvalidChars},
		{"invalid utf8", "bob\xff@example.net", DetailInvalidChars},
		{"no at sign", "not-an-address", DetailInvalid},
		{"display name", "Bob <bob@example.net>", DetailInvalid},
		{"two addresses", "a@example.net, b@example.net", DetailInvalid},
		{"plain", fixNew, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := checkAddress(tt.in); got != tt.want {
				t.Errorf("checkAddress = %q, want %q", got, tt.want)
			}
		})
	}

	fx := newMailFixture(t, wide)

	w := fx.email(fixPassword, "bö@example.net")
	if got := detail(t, w, "new_email"); w.Code != http.StatusBadRequest || got != DetailNonASCII {
		t.Errorf("answer = %d with detail %q, want 400 and %q", w.Code, got, DetailNonASCII)
	}
}

// Each step runs in its place: an earlier refusal wins over a later one.
func TestEmail_StepOrder(t *testing.T) {
	t.Parallel()

	t.Run("password before address", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		if w := fx.email(fixWrong, "not-an-address"); w.Code != http.StatusForbidden {
			t.Errorf("answer = %d, want 403", w.Code)
		}
	})

	t.Run("budget before password", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		drain(fx.h.limiter, account.WrongPasswordKey(fx.id.ID))

		if w := fx.email(fixWrong, fixNew); w.Code != http.StatusTooManyRequests {
			t.Errorf("answer = %d, want 429", w.Code)
		}
	})

	t.Run("request budget before address", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		drain(fx.h.limiter, mailRequestKey(fx.id.ID))

		if w := fx.email(fixPassword, "not-an-address"); w.Code != http.StatusTooManyRequests {
			t.Errorf("answer = %d, want 429", w.Code)
		}
	})

	t.Run("bad address spends no mailbox and no ceiling", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide, func(c *Config) {
			c.MailLimiter = ratelimit.New(1, time.Hour, 1)
			c.MailboxLimiter = ratelimit.New(1, time.Hour, 10)
		})

		if w := fx.email(fixPassword, "not-an-address"); w.Code != http.StatusBadRequest {
			t.Fatalf("answer = %d, want 400", w.Code)
		}

		if w := fx.email(fixPassword, fixNew); w.Code != http.StatusAccepted {
			t.Errorf("answer = %d, want 202 from an untouched ceiling", w.Code)
		}
	})

	t.Run("mailbox refusal before ceiling", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide, func(c *Config) {
			c.MailLimiter = ratelimit.New(2, time.Hour, 1)
			c.MailboxLimiter = ratelimit.New(1, time.Hour, 10)
		})

		for range 3 {
			if w := fx.email(fixPassword, fixNew); w.Code != http.StatusAccepted {
				t.Fatalf("answer = %d, want 202", w.Code)
			}
		}

		// Two refused resends spent no ceiling, so one request is left.
		if w := fx.email(fixPassword, "dave@example.net"); w.Code != http.StatusAccepted {
			t.Errorf("answer = %d, want 202", w.Code)
		}
	})
}

// A free address, a taken one, the caller's own and a refused resend look
// the same.
func TestEmail_EqualAnswers(t *testing.T) {
	t.Parallel()

	fx := newMailFixture(t, wide, func(c *Config) {
		c.MailboxLimiter = ratelimit.New(1, time.Hour, 10)
	})
	fx.store.taken[fixTaken] = true

	free := fx.email(fixPassword, fixNew)
	resend := fx.email(fixPassword, fixNew)
	taken := fx.email(fixPassword, fixTaken)
	own := fx.email(fixPassword, fx.id.Login)

	for name, w := range map[string]*httptest.ResponseRecorder{"free": free, "resend": resend, "taken": taken, "own": own} {
		if w.Code != http.StatusAccepted {
			t.Errorf("%s answer = %d, want 202", name, w.Code)
		}

		if w.Body.String() != free.Body.String() {
			t.Errorf("%s body = %q, want %q", name, w.Body.String(), free.Body.String())
		}

		for _, h := range []string{"Content-Type", "Cache-Control", "Set-Cookie"} {
			if w.Header().Get(h) != free.Header().Get(h) {
				t.Errorf("%s header %s = %q, want %q", name, h, w.Header().Get(h), free.Header().Get(h))
			}
		}
	}

	if free.Body.String() != "{\"accepted\":true}\n" && free.Body.String() != "{\"accepted\":true}" {
		t.Errorf("body = %q", free.Body.String())
	}
}

func TestEmail_Mails(t *testing.T) {
	t.Parallel()

	t.Run("free address gets the confirmation with a link", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		token := fx.requestAndToken(fixNew)

		sent := fx.sender.messages()
		if len(sent) != 1 {
			t.Fatalf("%d mails, want 1", len(sent))
		}

		if sent[0].From != fixFrom || len(sent[0].To) != 1 || sent[0].To[0] != fixNew {
			t.Errorf("envelope = %q to %q, want %q to %q", sent[0].From, sent[0].To, fixFrom, fixNew)
		}

		raw, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || len(raw) != 32 {
			t.Errorf("token decodes to %d bytes (%v), want 32", len(raw), err)
		}
	})

	t.Run("taken address gets the notice without a link", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		fx.store.taken[fixTaken] = true

		if w := fx.email(fixPassword, fixTaken); w.Code != http.StatusAccepted {
			t.Fatalf("answer = %d, want 202", w.Code)
		}

		taken := fx.mails("taken")
		if len(taken) != 1 || taken[0].To[0] != fixTaken || strings.Contains(taken[0].Body, "http") {
			t.Fatalf("mails = %+v, want one to the taken address without a link", taken)
		}

		if n := len(fx.mails("confirm")); n != 0 {
			t.Errorf("%d confirmation mails, want none", n)
		}

		if fx.memory.len() != 0 {
			t.Error("a pending change was stored for a taken address")
		}
	})

	t.Run("own address gets nothing and the store is not asked", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		fx.store.taken[fx.id.Login] = true

		if w := fx.email(fixPassword, fx.id.Login); w.Code != http.StatusAccepted {
			t.Fatalf("answer = %d, want 202", w.Code)
		}

		fx.noSideEffect()

		if n := fx.store.lookupCount(); n != 0 {
			t.Errorf("%d lookups, want none for the own login", n)
		}
	})

	t.Run("refused resend sends nothing", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide, func(c *Config) { c.MailboxLimiter = ratelimit.New(1, time.Hour, 10) })
		fx.requestAndToken(fixNew)

		if w := fx.email(fixPassword, fixNew); w.Code != http.StatusAccepted {
			t.Fatalf("answer = %d, want 202", w.Code)
		}

		if n := len(fx.mails("confirm")); n != 1 {
			t.Errorf("%d confirmation mails, want 1", n)
		}
	})

	t.Run("mailbox limit counts by mail.MailboxKey", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide, func(c *Config) { c.MailboxLimiter = ratelimit.New(1, time.Hour, 10) })
		fx.requestAndToken("bob@example.net")

		if w := fx.email(fixPassword, "Bob@Example.NET"); w.Code != http.StatusAccepted {
			t.Fatalf("answer = %d, want 202", w.Code)
		}

		if n := len(fx.mails("confirm")); n != 1 {
			t.Errorf("%d confirmation mails, want 1 for one mailbox", n)
		}
	})
}

func TestEmail_Normalize(t *testing.T) {
	t.Parallel()

	fx := newMailFixture(t, wide, func(c *Config) { c.Normalize = strings.ToLower })

	token := fx.requestAndToken("Bob@Example.NET")

	if w := fx.confirm(token); w.Code != http.StatusOK {
		t.Fatalf("confirm = %d, want 200", w.Code)
	}

	calls := fx.store.setCalls()
	if len(calls) != 1 || calls[0].newLogin != "bob@example.net" {
		t.Errorf("SetLogin calls = %+v, want the normalized login", calls)
	}
}

func TestEmail_TokenIsStoredAsHashOnly(t *testing.T) {
	t.Parallel()

	fx := newMailFixture(t, wide)
	token := fx.requestAndToken(fixNew)

	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		t.Fatal(err)
	}

	var plain TokenHash
	copy(plain[:], raw)

	if _, err := fx.memory.Take(t.Context(), plain, fixStart); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the store answers to the raw token bytes: %v", err)
	}

	change, err := fx.memory.Take(t.Context(), hashEmailToken(token), fixStart)
	if err != nil {
		t.Fatalf("the store does not hold the domain separated hash: %v", err)
	}

	if change.AccountID != fx.id.ID || change.OldLogin != fx.id.Login || change.NewLogin != fixNew {
		t.Errorf("change = %+v", change)
	}

	if want := fixStart.Add(time.Hour); !change.Expires.Equal(want) {
		t.Errorf("expires = %v, want %v", change.Expires, want)
	}

	fx.notLogged(token)
}

func TestEmail_TokensAreUnique(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}

	for range 50 {
		token, _, err := newEmailToken()
		if err != nil {
			t.Fatal(err)
		}

		if seen[token] {
			t.Fatalf("token %q repeated", token)
		}

		seen[token] = true
	}
}

func TestEmailConfirm(t *testing.T) {
	t.Parallel()

	t.Run("changes the login and answers an empty 200 without a cookie", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		token := fx.requestAndToken(fixNew)

		w := fx.confirm(token)
		if w.Code != http.StatusOK || w.Body.Len() != 0 {
			t.Fatalf("answer = %d %q, want an empty 200", w.Code, w.Body.String())
		}

		if got := w.Header().Values("Set-Cookie"); len(got) != 0 {
			t.Errorf("Set-Cookie = %v, want none", got)
		}

		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", got)
		}

		calls := fx.store.setCalls()
		want := setCall{fx.id.ID, fx.id.Login, fixNew}

		if len(calls) != 1 || calls[0] != want {
			t.Errorf("SetLogin calls = %+v, want [%+v]", calls, want)
		}
	})

	t.Run("needs no session", func(t *testing.T) {
		t.Parallel()

		asked := false
		fx := newMailFixture(t, wide, func(c *Config) {
			c.CurrentIdentity = func(*http.Request) (account.Identity, bool, error) {
				asked = true

				return account.Identity{}, false, nil
			}
		})
		fx.store.takenErr = nil

		// The request goes through the page's own store and pending records, so
		// seed the pending change directly: the session of a request would be
		// refused here.
		token, hash, err := newEmailToken()
		if err != nil {
			t.Fatal(err)
		}

		change := Change{AccountID: fx.id.ID, OldLogin: fx.id.Login, NewLogin: fixNew, Expires: fixStart.Add(time.Hour)}
		if err := fx.memory.Put(t.Context(), hash, change); err != nil {
			t.Fatal(err)
		}

		if w := fx.confirm(token); w.Code != http.StatusOK {
			t.Errorf("answer = %d, want 200", w.Code)
		}

		if asked {
			t.Error("the confirm handler asked for a session")
		}
	})

	t.Run("replay answers token_invalid", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		token := fx.requestAndToken(fixNew)

		if w := fx.confirm(token); w.Code != http.StatusOK {
			t.Fatalf("first answer = %d, want 200", w.Code)
		}

		w := fx.confirm(token)
		if w.Code != http.StatusBadRequest || code(t, w) != CodeTokenInvalid {
			t.Errorf("replay = %d %q, want 400 %q", w.Code, code(t, w), CodeTokenInvalid)
		}

		if n := len(fx.store.setCalls()); n != 1 {
			t.Errorf("%d SetLogin calls, want 1", n)
		}
	})

	t.Run("unknown token", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)

		for _, token := range []string{"", "nope", strings.Repeat("A", 43)} {
			w := fx.confirm(token)
			if w.Code != http.StatusBadRequest || code(t, w) != CodeTokenInvalid {
				t.Errorf("token %q = %d %q, want 400 %q", token, w.Code, code(t, w), CodeTokenInvalid)
			}
		}

		if n := len(fx.store.setCalls()); n != 0 {
			t.Errorf("%d SetLogin calls, want none", n)
		}
	})

	t.Run("life of one hour", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name   string
			after  time.Duration
			wantOK bool
		}{
			{"just before the end", time.Hour - time.Second, true},
			{"at the end", time.Hour, false},
			{"after the end", time.Hour + time.Minute, false},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				fx := newMailFixture(t, wide)
				token := fx.requestAndToken(fixNew)

				fx.clock.advance(tt.after)

				w := fx.confirm(token)
				if tt.wantOK && w.Code != http.StatusOK {
					t.Errorf("answer = %d, want 200", w.Code)
				}

				if !tt.wantOK && (w.Code != http.StatusBadRequest || code(t, w) != CodeTokenInvalid) {
					t.Errorf("answer = %d %q, want 400 %q", w.Code, code(t, w), CodeTokenInvalid)
				}

				if !tt.wantOK && len(fx.store.setCalls()) != 0 {
					t.Error("an expired token changed the login")
				}
			})
		}
	})

	t.Run("a new request replaces the pending change", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		first := fx.requestAndToken(fixNew)
		second := fx.requestAndToken("dave@example.net")

		if w := fx.confirm(first); w.Code != http.StatusBadRequest || code(t, w) != CodeTokenInvalid {
			t.Errorf("old token = %d %q, want 400 %q", w.Code, code(t, w), CodeTokenInvalid)
		}

		if w := fx.confirm(second); w.Code != http.StatusOK {
			t.Fatalf("new token = %d, want 200", w.Code)
		}

		calls := fx.store.setCalls()
		if len(calls) != 1 || calls[0].newLogin != "dave@example.net" {
			t.Errorf("SetLogin calls = %+v, want the second address only", calls)
		}
	})

	t.Run("a request for a taken address cancels the pending change", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		token := fx.requestAndToken(fixNew)

		fx.store.taken[fixTaken] = true

		if w := fx.email(fixPassword, fixTaken); w.Code != http.StatusAccepted {
			t.Fatalf("answer = %d, want 202", w.Code)
		}

		if w := fx.confirm(token); w.Code != http.StatusBadRequest {
			t.Errorf("old token = %d, want 400", w.Code)
		}
	})

	t.Run("a login taken in between", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		token := fx.requestAndToken(fixNew)

		fx.store.setErr = ErrConflict

		w := fx.confirm(token)
		if w.Code != http.StatusBadRequest || code(t, w) != CodeTokenInvalid {
			t.Fatalf("answer = %d %q, want 400 %q", w.Code, code(t, w), CodeTokenInvalid)
		}

		// The same body as an unknown token: nothing tells the two apart.
		if unknown := fx.confirm("nope"); unknown.Body.String() != w.Body.String() {
			t.Errorf("conflict body %q differs from unknown token body %q", w.Body.String(), unknown.Body.String())
		}

		fx.wait()

		if n := len(fx.sender.messages()); n != 1 {
			t.Errorf("%d mails, want only the confirmation", n)
		}

		if fx.changes.count() != 0 {
			t.Error("Changed ran for a refused change")
		}
	})

	t.Run("another store error answers 500 and does not put the token back", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		token := fx.requestAndToken(fixNew)

		fx.store.setErr = errors.New("db down")

		w := fx.confirm(token)
		if w.Code != http.StatusInternalServerError || code(t, w) != api.CodeInternal {
			t.Fatalf("answer = %d %q, want 500 %q", w.Code, code(t, w), api.CodeInternal)
		}

		fx.store.setErr = nil

		if w := fx.confirm(token); w.Code != http.StatusBadRequest || code(t, w) != CodeTokenInvalid {
			t.Errorf("retry = %d %q, want 400 %q", w.Code, code(t, w), CodeTokenInvalid)
		}
	})

	t.Run("pending store failure answers 500", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		fx.setTake(errors.New("db down"))

		w := fx.confirm("anything")
		if w.Code != http.StatusInternalServerError || code(t, w) != api.CodeInternal {
			t.Errorf("answer = %d %q, want 500 %q", w.Code, code(t, w), api.CodeInternal)
		}
	})

	t.Run("refusals before the token", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)

		cross := post(fx.h.EmailConfirm(), map[string]string{"token": "x"}, func(r *http.Request) {
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		})
		if cross.Code != http.StatusForbidden {
			t.Errorf("cross origin = %d, want 403", cross.Code)
		}

		extra := post(fx.h.EmailConfirm(), `{"token":"x","new_email":"evil@example.net"}`)
		if extra.Code != http.StatusBadRequest || code(t, extra) != api.CodeInvalidArgument {
			t.Errorf("extra field = %d %q, want 400", extra.Code, code(t, extra))
		}

		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/confirm", nil)
		w := httptest.NewRecorder()
		fx.h.EmailConfirm().ServeHTTP(w, r)

		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("GET = %d, want 405", w.Code)
		}

		if len(fx.store.setCalls()) != 0 {
			t.Error("a refused request changed a login")
		}
	})

	t.Run("the write comes from the stored record", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		token := fx.requestAndToken(fixNew)

		// The body offers an account and a login. The decoder refuses both, and
		// the plain token still works afterwards.
		bad := post(fx.h.EmailConfirm(), map[string]string{"token": token, "account_id": "other", "new_login": "evil@example.net"})
		if bad.Code != http.StatusBadRequest {
			t.Fatalf("answer = %d, want 400", bad.Code)
		}

		if w := fx.confirm(token); w.Code != http.StatusOK {
			t.Fatalf("answer = %d, want 200", w.Code)
		}

		if calls := fx.store.setCalls(); len(calls) != 1 || calls[0].id != fx.id.ID || calls[0].newLogin != fixNew {
			t.Errorf("SetLogin calls = %+v", calls)
		}
	})
}

func TestEmailConfirm_Notice(t *testing.T) {
	t.Parallel()

	fx := newMailFixture(t, wide)
	token := fx.requestAndToken(fixNew)

	if w := fx.confirm(token); w.Code != http.StatusOK {
		t.Fatalf("answer = %d, want 200", w.Code)
	}

	notice := fx.mails("notice")
	if len(notice) != 1 {
		t.Fatalf("%d notice mails, want 1", len(notice))
	}

	got := notice[0]
	if got.From != fixFrom || len(got.To) != 1 || got.To[0] != fx.id.Login {
		t.Errorf("envelope = %q to %q, want %q to the old address", got.From, got.To, fixFrom)
	}

	if strings.Contains(got.Body, token) || strings.Contains(got.Body, "http") {
		t.Errorf("notice holds a token or a link: %q", got.Body)
	}

	if !strings.Contains(got.Body, fixNew) || !strings.Contains(got.Body, fixStart.Format(time.RFC3339)) {
		t.Errorf("notice = %q, want the new login and the time", got.Body)
	}
}

func TestEmailConfirm_Changed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		err     error
		panics  any
		wantLog string
	}{
		{name: "runs after the change"},
		{name: "error", err: secretError{}, wantLog: "changed callback failed with page.secretError"},
		{name: "panic", panics: secretText, wantLog: "changed callback panicked with string"},
		{name: "abort handler panic", panics: http.ErrAbortHandler, wantLog: "changed callback panicked with"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fx := newMailFixture(t, wide)
			fx.changes.err = tt.err
			fx.changes.panic = tt.panics

			token := fx.requestAndToken(fixNew)

			if w := fx.confirm(token); w.Code != http.StatusOK {
				t.Fatalf("answer = %d, want 200 whatever the callback does", w.Code)
			}

			fx.wait()

			if fx.changes.count() != 1 || fx.changes.calls[0] != [2]string{fx.id.ID, fixNew} {
				t.Errorf("Changed calls = %v, want one with the account and the new login", fx.changes.calls)
			}

			if len(fx.store.setCalls()) != 1 {
				t.Error("the change was undone or never written")
			}

			if n := len(fx.mails("notice")); n != 1 {
				t.Errorf("%d notice mails, want 1 after a failing callback", n)
			}

			if tt.wantLog != "" && !strings.Contains(fx.logs.String(), tt.wantLog) {
				t.Errorf("log lacks %q: %s", tt.wantLog, fx.logs.String())
			}

			fx.notLogged(secretText, "carol-private")
		})
	}
}

// A failing or panicking mail never reaches the caller, and the log names the
// type, never the address.
func TestEmail_SendFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		sender  func(s *recSender)
		config  func(c *Config)
		wantLog string
	}{
		{
			name:    "sender error",
			sender:  func(s *recSender) { s.fail = secretError{} },
			wantLog: "send failed with page.secretError",
		},
		{
			name:    "smtp error",
			sender:  func(s *recSender) { s.fail = &mail.Error{Stage: "rcpt", Code: 550, Reply: secretText} },
			wantLog: "stage rcpt code 550",
		},
		{
			name:    "sender panic",
			sender:  func(s *recSender) { s.panicWith = secretText },
			wantLog: "sender panicked with string",
		},
		{
			name:    "sender aborts the handler",
			sender:  func(s *recSender) { s.panicWith = http.ErrAbortHandler },
			wantLog: "sender panicked with",
		},
		{
			name: "text function panic",
			config: func(c *Config) {
				c.Texts.Confirm = func(string, string) mail.Message { panic(secretText) }
			},
			wantLog: "text function panicked with string",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fx := newMailFixture(t, wide, func(c *Config) {
				if tt.config != nil {
					tt.config(c)
				}
			})

			if tt.sender != nil {
				tt.sender(fx.sender)
			}

			w := fx.email(fixPassword, fixNew)
			if w.Code != http.StatusAccepted {
				t.Fatalf("answer = %d, want 202 whatever the send does", w.Code)
			}

			fx.wait()

			if !strings.Contains(fx.logs.String(), tt.wantLog) {
				t.Errorf("log lacks %q: %s", tt.wantLog, fx.logs.String())
			}

			fx.notLogged(secretText, "carol-private", fixNew)
		})
	}
}

// The answer does not wait for the mail.
func TestEmail_AnswersBeforeTheMailLeaves(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	started := make(chan struct{})

	fx := newMailFixture(t, wide, func(c *Config) {
		c.Sender = senderFunc(func(ctx context.Context, _ mail.Message) error {
			close(started)

			select {
			case <-release:
			case <-ctx.Done():
			}

			return nil
		})
	})

	done := make(chan *httptest.ResponseRecorder, 1)

	go func() { done <- fx.email(fixPassword, fixNew) }()

	select {
	case w := <-done:
		if w.Code != http.StatusAccepted {
			t.Fatalf("answer = %d, want 202", w.Code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the answer waited for the mail")
	}

	<-started

	// Wait reports a mail still in flight, and ends once it is out.
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	if err := fx.h.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Wait = %v, want the deadline", err)
	}

	close(release)
	fx.wait()
}

// senderFunc is a [mail.Sender] from a function.
type senderFunc func(ctx context.Context, m mail.Message) error

func (f senderFunc) Send(ctx context.Context, m mail.Message) error { return f(ctx, m) }

// A queued account is unknown to FindByLogin, whose session may still be alive.
// The request is refused like a wrong password, and a change that was pending
// before the queueing is refused by SetLogin with ErrConflict.
func TestEmail_QueuedAccount(t *testing.T) {
	t.Parallel()

	// queue makes the session of the fixture hold a login the store no longer
	// knows, which is what a queued account looks like to VerifyPassword.
	queue := func(fx *mailFixture) {
		gone := account.Identity{ID: fx.id.ID, Login: "queued-" + fx.id.Login}
		fx.h.current = func(*http.Request) (account.Identity, bool, error) { return gone, true, nil }
	}

	t.Run("the request answers 403 and sends nothing", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		queue(fx)

		w := fx.email(fixPassword, fixNew)
		if w.Code != http.StatusForbidden || code(t, w) != account.CodeInvalidCredentials {
			t.Fatalf("answer = %d %q, want 403 %q", w.Code, code(t, w), account.CodeInvalidCredentials)
		}

		fx.wait()

		if n := len(fx.sender.messages()); n != 0 {
			t.Errorf("%d mails, want none", n)
		}

		if n := fx.store.lookupCount(); n != 0 {
			t.Errorf("%d address lookups, want none before the password check passed", n)
		}
	})

	t.Run("a pending change answers token_invalid when SetLogin refuses it", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide)
		token := fx.requestAndToken(fixNew)

		// The deletion was queued after the request: SetLogin finds no row.
		fx.store.setErr = ErrConflict

		w := fx.confirm(token)
		if w.Code != http.StatusBadRequest || code(t, w) != CodeTokenInvalid {
			t.Fatalf("answer = %d %q, want 400 %q", w.Code, code(t, w), CodeTokenInvalid)
		}

		if calls := fx.store.setCalls(); len(calls) != 1 || calls[0].id != fx.id.ID || calls[0].oldLogin != fx.id.Login {
			t.Errorf("SetLogin calls = %+v, want one for the stored account and its old login", calls)
		}

		fx.wait()

		if n := len(fx.mails("notice")); n != 0 {
			t.Errorf("%d notices, want none for a change that did not happen", n)
		}

		if fx.changes.count() != 0 {
			t.Error("Changed ran for a refused change")
		}
	})
}

func TestEmail_Ceiling(t *testing.T) {
	t.Parallel()

	t.Run("answers 429 for every address alike", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide, func(c *Config) { c.MailLimiter = ratelimit.New(1, time.Hour, 1) })
		fx.store.taken[fixTaken] = true

		if w := fx.email(fixPassword, fixNew); w.Code != http.StatusAccepted {
			t.Fatalf("first = %d, want 202", w.Code)
		}

		var bodies []string

		for _, to := range []string{"dave@example.net", fixTaken, fx.id.Login, fixNew} {
			w := fx.email(fixPassword, to)
			if w.Code != http.StatusTooManyRequests {
				t.Errorf("%s = %d, want 429", to, w.Code)
			}

			bodies = append(bodies, w.Body.String())
		}

		for _, b := range bodies[1:] {
			if b != bodies[0] {
				t.Errorf("body %q differs from %q", b, bodies[0])
			}
		}
	})

	t.Run("is never refunded", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide, func(c *Config) { c.MailLimiter = ratelimit.New(1, time.Hour, 1) })
		fx.setPut(errors.New("db down"))

		if w := fx.email(fixPassword, fixNew); w.Code != http.StatusInternalServerError {
			t.Fatalf("first = %d, want 500", w.Code)
		}

		fx.setPut(nil)

		if w := fx.email(fixPassword, fixNew); w.Code != http.StatusTooManyRequests {
			t.Errorf("second = %d, want 429 from a spent ceiling", w.Code)
		}
	})

	t.Run("is spent by the own and the taken address", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, wide, func(c *Config) { c.MailLimiter = ratelimit.New(2, time.Hour, 1) })
		fx.store.taken[fixTaken] = true

		fx.email(fixPassword, fx.id.Login)
		fx.email(fixPassword, fixTaken)

		if w := fx.email(fixPassword, fixNew); w.Code != http.StatusTooManyRequests {
			t.Errorf("answer = %d, want 429", w.Code)
		}
	})
}

func TestEmail_MailboxLimit(t *testing.T) {
	t.Parallel()

	fx := newMailFixture(t, wide)

	for i := range 5 {
		if w := fx.email(fixPassword, fixNew); w.Code != http.StatusAccepted {
			t.Fatalf("request %d = %d, want 202", i+1, w.Code)
		}
	}

	if n := len(fx.mails("confirm")); n != 3 {
		t.Errorf("%d confirmation mails, want the default of 3 per hour", n)
	}
}

// The wrong password budget is the one of POST password: both count under
// account.WrongPasswordKey in one limiter.
func TestEmail_WrongPasswordBudget(t *testing.T) {
	t.Parallel()

	t.Run("a wrong password spends a token of the shared key", func(t *testing.T) {
		t.Parallel()

		limiter := ratelimit.New(1, time.Hour, 100)
		fx := newMailFixture(t, func(c *Config) { c.AccountLimiter = limiter })

		if w := fx.email(fixWrong, fixNew); w.Code != http.StatusForbidden || code(t, w) != account.CodeInvalidCredentials {
			t.Fatalf("answer = %d %q, want 403 %q", w.Code, code(t, w), account.CodeInvalidCredentials)
		}

		if ok, _ := limiter.Peek(account.WrongPasswordKey(fx.id.ID)); ok {
			t.Error("the shared key still has a token after a wrong password")
		}
	})

	t.Run("a spent shared key refuses before the password is derived", func(t *testing.T) {
		t.Parallel()

		limiter := ratelimit.New(2, time.Hour, 100)
		fx := newMailFixture(t, func(c *Config) { c.AccountLimiter = limiter })

		// What two wrong passwords on POST password leave behind.
		limiter.Take(account.WrongPasswordKey(fx.id.ID))
		limiter.Take(account.WrongPasswordKey(fx.id.ID))

		if w := fx.email(fixPassword, fixNew); w.Code != http.StatusTooManyRequests {
			t.Errorf("answer = %d, want 429 for the right password too", w.Code)
		}
	})

	t.Run("only a wrong password spends a token", func(t *testing.T) {
		t.Parallel()

		fx := newMailFixture(t, func(c *Config) { c.AccountLimiter = ratelimit.New(3, time.Hour, 100) })

		want := []struct {
			password string
			code     int
		}{
			{fixWrong, http.StatusForbidden},
			{fixPassword, http.StatusAccepted},
			{fixWrong, http.StatusForbidden},
			{fixWrong, http.StatusForbidden},
			{fixPassword, http.StatusTooManyRequests},
		}

		for i, step := range want {
			if w := fx.email(step.password, fixNew); w.Code != step.code {
				t.Fatalf("step %d = %d, want %d", i+1, w.Code, step.code)
			}
		}
	})

	t.Run("another account has its own budget", func(t *testing.T) {
		t.Parallel()

		limiter := ratelimit.New(1, time.Hour, 100)
		fx := newMailFixture(t, func(c *Config) { c.AccountLimiter = limiter })
		drain(limiter, account.WrongPasswordKey("some-other-account"))

		if w := fx.email(fixPassword, fixNew); w.Code != http.StatusAccepted {
			t.Errorf("answer = %d, want 202", w.Code)
		}
	})
}

// The mail change and the real POST password handler of the account package
// spend one budget when the site passes them one limiter value.
func TestEmail_SharesTheBudgetWithThePasswordChange(t *testing.T) {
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

			const password = "fake-handler-password-one"

			svc, _ := newAccounts(t)
			id := signupAccount(t, svc, fixLogin, password)
			sess := session{id: id, ok: true}

			passwordLimiter := ratelimit.New(1, time.Hour, 10)
			pageLimiter := passwordLimiter

			if !tt.shared {
				pageLimiter = ratelimit.New(1, time.Hour, 10)
			}

			pw, err := account.NewHandlers(account.HandlerConfig{
				Service:         svc,
				StartSession:    func(context.Context, http.ResponseWriter, *http.Request, account.Identity) error { return nil },
				EndSession:      func(context.Context, http.ResponseWriter, *http.Request) error { return nil },
				CurrentIdentity: sess.current,
				AccountLimiter:  passwordLimiter,
			})
			if err != nil {
				t.Fatalf("account.NewHandlers: %v", err)
			}

			fx := newMailFixture(t, func(c *Config) {
				c.Accounts = svc
				c.CurrentIdentity = sess.current
				c.AccountLimiter = pageLimiter
			})

			// A wrong password on POST password...
			if w := wrongPassword(t, pw.ChangePassword()); w.Code != http.StatusForbidden {
				t.Fatalf("wrong password = %d %s, want 403", w.Code, w.Body.String())
			}

			// ...is seen by the mail change, which refuses even the right one.
			w := post(fx.h.Email(), map[string]string{"current_password": password, "new_email": fixNew})

			want := http.StatusAccepted
			if tt.shared {
				want = http.StatusTooManyRequests
			}

			if w.Code != want {
				t.Errorf("mail change = %d, want %d", w.Code, want)
			}
		})
	}
}

func TestEmail_RequestBudgetKeyIsNotTheWrongPasswordKey(t *testing.T) {
	t.Parallel()

	id := "acct-1"
	if mailRequestKey(id) == account.WrongPasswordKey(id) || strings.Contains(mailRequestKey(id), id) {
		t.Errorf("mail request key %q must differ from %q and hide the id", mailRequestKey(id), account.WrongPasswordKey(id))
	}
}

func TestEmail_OffAnswers404(t *testing.T) {
	t.Parallel()

	fx := newMailFixture(t, func(c *Config) { c.Pending = nil })

	for name, h := range map[string]http.Handler{"email": fx.h.Email(), "confirm": fx.h.EmailConfirm()} {
		w := post(h, map[string]string{"token": "x"})
		if w.Code != http.StatusNotFound || code(t, w) != api.CodeNotFound {
			t.Errorf("%s = %d %q, want 404 %q", name, w.Code, code(t, w), api.CodeNotFound)
		}
	}
}

func TestWait(t *testing.T) {
	t.Parallel()

	fx := newMailFixture(t, wide)

	// Nothing in flight: Wait returns at once.
	if err := fx.h.Wait(t.Context()); err != nil {
		t.Errorf("Wait = %v, want nil", err)
	}
}
