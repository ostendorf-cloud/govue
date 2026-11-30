// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

// answerOf decodes the 200 body of the deletion or the revocation.
func answerOf(t *testing.T, w *httptest.ResponseRecorder) delAnswer {
	t.Helper()

	var a delAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatalf("body %q: %v", w.Body.String(), err)
	}

	return a
}

func TestDelete_Queues(t *testing.T) {
	t.Parallel()

	fx := newDelFixture(t)

	// A pending mail change of the account holds the new address.
	if err := fx.pending.Put(t.Context(), hashA, Change{
		AccountID: fx.id.ID, OldLogin: fx.id.Login, NewLogin: fixNew, Expires: fixStart.Add(time.Hour),
	}); err != nil {
		t.Fatalf("Put: %v", err)
	}

	w := fx.del(fixPassword)
	if w.Code != http.StatusOK {
		t.Fatalf("answer = %d %s, want 200", w.Code, w.Body.String())
	}

	got := answerOf(t, w)
	if want := fixStart.Add(DefaultDeleteGrace); !got.Due.Equal(want) {
		t.Errorf("due = %v, want %v", got.Due, want)
	}

	if got.SessionsEnded == nil || !*got.SessionsEnded {
		t.Errorf("sessions_ended = %v, want true", got.SessionsEnded)
	}

	if !fx.store.Queued(fx.id.ID) {
		t.Error("the account is not queued")
	}

	if ended := fx.ends.ended(); !slices.Equal(ended, []string{fx.id.ID}) {
		t.Errorf("sessions ended for %v, want only the account", ended)
	}

	if n := fx.memory.len(); n != 0 {
		t.Errorf("%d pending changes left, want none", n)
	}

	sent := fx.notices()
	if len(sent) != 1 || !slices.Equal(sent[0].To, []string{fx.id.Login}) || sent[0].From != fixFrom {
		t.Fatalf("notices = %+v, want one to the login of the session", sent)
	}

	if want := "due: " + fixStart.Add(DefaultDeleteGrace).Format(time.RFC3339); !strings.Contains(sent[0].Body, want) {
		t.Errorf("notice body %q lacks %q", sent[0].Body, want)
	}

	// The store got the hash of exactly the token in the mail.
	if calls := fx.store.queueCalls(); len(calls) != 1 || calls[0] != hashDeleteToken(fx.token()) {
		t.Errorf("QueueDeletion calls = %v, want one with the hash of the mailed token", calls)
	}

	fx.notLogged(fixPassword, fx.token(), fx.id.Login)
}

func TestDelete_Grace(t *testing.T) {
	t.Parallel()

	fx := newDelFixture(t, func(c *Config) { c.DeleteGrace = 48 * time.Hour })

	w := fx.del(fixPassword)
	if w.Code != http.StatusOK {
		t.Fatalf("answer = %d, want 200", w.Code)
	}

	if want := fixStart.Add(48 * time.Hour); !answerOf(t, w).Due.Equal(want) {
		t.Errorf("due = %v, want %v", answerOf(t, w).Due, want)
	}
}

func TestDelete_RefusalsLeaveNothingBehind(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		change   []func(*Config)
		do       func(fx *delFixture) *httptest.ResponseRecorder
		wantCode int
		wantErr  string
	}{
		{
			name: "wrong method",
			do: func(fx *delFixture) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				fx.h.Delete().ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/delete", nil))

				return w
			},
			wantCode: http.StatusMethodNotAllowed,
			wantErr:  "method_not_allowed",
		},
		{
			name: "cross origin",
			do: func(fx *delFixture) *httptest.ResponseRecorder {
				return post(fx.h.Delete(), map[string]string{"current_password": fixPassword},
					func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") })
			},
			wantCode: http.StatusForbidden,
			wantErr:  api.CodePermissionDenied,
		},
		{
			name: "wrong content type",
			do: func(fx *delFixture) *httptest.ResponseRecorder {
				return post(fx.h.Delete(), `{"current_password":"x"}`,
					func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") })
			},
			wantCode: http.StatusUnsupportedMediaType,
			wantErr:  api.CodeUnsupportedMediaType,
		},
		{
			name: "unknown field",
			do: func(fx *delFixture) *httptest.ResponseRecorder {
				return post(fx.h.Delete(), `{"current_password":"x","extra":1}`)
			},
			wantCode: http.StatusBadRequest,
			wantErr:  api.CodeInvalidArgument,
		},
		{
			name: "no session",
			change: []func(*Config){func(c *Config) {
				c.CurrentIdentity = func(*http.Request) (account.Identity, bool, error) { return account.Identity{}, false, nil }
			}},
			do:       func(fx *delFixture) *httptest.ResponseRecorder { return fx.del(fixPassword) },
			wantCode: http.StatusUnauthorized,
			wantErr:  api.CodeUnauthenticated,
		},
		{
			name: "session store down",
			change: []func(*Config){func(c *Config) {
				c.CurrentIdentity = func(*http.Request) (account.Identity, bool, error) {
					return account.Identity{}, false, errFake
				}
			}},
			do:       func(fx *delFixture) *httptest.ResponseRecorder { return fx.del(fixPassword) },
			wantCode: http.StatusServiceUnavailable,
			wantErr:  api.CodeInternal,
		},
		{
			name:     "wrong password",
			do:       func(fx *delFixture) *httptest.ResponseRecorder { return fx.del(fixWrong) },
			wantCode: http.StatusForbidden,
			wantErr:  account.CodeInvalidCredentials,
		},
		{
			name: "wrong password budget spent",
			do: func(fx *delFixture) *httptest.ResponseRecorder {
				drain(fx.h.limiter, account.WrongPasswordKey(fx.id.ID))

				return fx.del(fixPassword)
			},
			wantCode: http.StatusTooManyRequests,
			wantErr:  api.CodeTooManyRequests,
		},
		{
			name: "refused by AllowDelete with an api error",
			change: []func(*Config){func(c *Config) {
				c.AllowDelete = func(*http.Request, string) error {
					return api.New(http.StatusConflict, "team_owner", "hand the team over first")
				}
			}},
			do:       func(fx *delFixture) *httptest.ResponseRecorder { return fx.del(fixPassword) },
			wantCode: http.StatusConflict,
			wantErr:  "team_owner",
		},
		{
			name: "refused by AllowDelete with another error",
			change: []func(*Config){func(c *Config) {
				c.AllowDelete = func(*http.Request, string) error { return secretError{} }
			}},
			do:       func(fx *delFixture) *httptest.ResponseRecorder { return fx.del(fixPassword) },
			wantCode: http.StatusForbidden,
			wantErr:  api.CodePermissionDenied,
		},
		{
			name: "queue store fails",
			do: func(fx *delFixture) *httptest.ResponseRecorder {
				fx.store.setQueueErr(errFake)

				return fx.del(fixPassword)
			},
			wantCode: http.StatusInternalServerError,
			wantErr:  api.CodeInternal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fx := newDelFixture(t, tt.change...)

			w := tt.do(fx)
			if w.Code != tt.wantCode || code(t, w) != tt.wantErr {
				t.Fatalf("answer = %d %q (%s), want %d %q", w.Code, code(t, w), w.Body.String(), tt.wantCode, tt.wantErr)
			}

			// A body that says more than its code is a leaked cause.
			for _, leak := range []string{"marker-cause-text", secretText, fixPassword, fixWrong} {
				if strings.Contains(w.Body.String(), leak) {
					t.Errorf("the answer holds %q: %s", leak, w.Body.String())
				}
			}

			if fx.store.Queued(fx.id.ID) {
				t.Error("the account is queued")
			}

			if n := len(fx.notices()); n != 0 {
				t.Errorf("%d notices were sent, want none", n)
			}

			if ended := fx.ends.ended(); len(ended) != 0 {
				t.Errorf("sessions ended for %v, want none", ended)
			}

			fx.notLogged(fixPassword, fixWrong, secretText)
		})
	}
}

func TestDelete_AllowDeleteRunsAfterThePassword(t *testing.T) {
	t.Parallel()

	var calls []string

	fx := newDelFixture(t, func(c *Config) {
		c.AllowDelete = func(_ *http.Request, id string) error {
			calls = append(calls, id)

			return nil
		}
	})

	if w := fx.del(fixWrong); w.Code != http.StatusForbidden {
		t.Fatalf("wrong password = %d, want 403", w.Code)
	}

	if len(calls) != 0 {
		t.Fatalf("AllowDelete ran %d times for a wrong password, want none", len(calls))
	}

	if w := fx.del(fixPassword); w.Code != http.StatusOK {
		t.Fatalf("right password = %d, want 200", w.Code)
	}

	if !slices.Equal(calls, []string{fx.id.ID}) {
		t.Errorf("AllowDelete got %v, want the account of the session", calls)
	}
}

func TestDelete_WrongPasswordSpendsOneToken(t *testing.T) {
	t.Parallel()

	limiter := ratelimit.New(1, time.Hour, 100)
	fx := newDelFixture(t, func(c *Config) { c.AccountLimiter = limiter })

	if w := fx.del(fixWrong); w.Code != http.StatusForbidden {
		t.Fatalf("answer = %d, want 403", w.Code)
	}

	if ok, _ := limiter.Peek(account.WrongPasswordKey(fx.id.ID)); ok {
		t.Error("the key still has a token after a wrong password")
	}
}

// A repeat answers the 401 of a dead session, before any password is checked.
func TestDelete_RepeatAnswers401(t *testing.T) {
	t.Parallel()

	limiter := ratelimit.New(1, time.Hour, 100)
	fx := newDelFixture(t, func(c *Config) { c.AccountLimiter = limiter })

	first := fx.del(fixPassword)
	if first.Code != http.StatusOK {
		t.Fatalf("first = %d, want 200", first.Code)
	}

	token := fx.token()

	for _, password := range []string{fixPassword, fixWrong} {
		w := fx.del(password)
		if w.Code != http.StatusUnauthorized || code(t, w) != api.CodeUnauthenticated {
			t.Fatalf("repeat = %d %q, want 401 %q", w.Code, code(t, w), api.CodeUnauthenticated)
		}
	}

	if n := len(fx.notices()); n != 1 {
		t.Errorf("%d notices, want the first only", n)
	}

	if ok, _ := limiter.Peek(account.WrongPasswordKey(fx.id.ID)); !ok {
		t.Error("a repeat spent a token of the wrong password budget")
	}

	if calls := fx.store.queueCalls(); len(calls) != 1 {
		t.Errorf("QueueDeletion ran %d times, want once", len(calls))
	}

	// The token of the first request still works: nothing replaced it.
	if w := fx.revoke(token); w.Code != http.StatusOK {
		t.Errorf("revoke = %d, want 200", w.Code)
	}
}

// Two concurrent requests of one account: the loser answers 200 with the
// stored due time, sends no mail and discards its hash.
func TestDelete_LostRace(t *testing.T) {
	t.Parallel()

	var fx *delFixture

	fx = newDelFixture(t, func(c *Config) {
		// The session lookup of this request ran before the other one queued.
		c.CurrentIdentity = func(*http.Request) (account.Identity, bool, error) { return fx.id, true, nil }
	})

	firstDue := fixStart.Add(24 * time.Hour)
	if queued, _, err := fx.store.MemoryDeletions.QueueDeletion(t.Context(), fx.id.ID, hashB, firstDue); err != nil || !queued {
		t.Fatalf("QueueDeletion = %v %v, want queued", queued, err)
	}

	w := fx.del(fixPassword)
	if w.Code != http.StatusOK {
		t.Fatalf("answer = %d %s, want 200", w.Code, w.Body.String())
	}

	if got := answerOf(t, w).Due; !got.Equal(firstDue) {
		t.Errorf("due = %v, want the stored %v", got, firstDue)
	}

	if n := len(fx.notices()); n != 0 {
		t.Errorf("%d notices, want none for a token nobody stored", n)
	}

	// The sessions end anyway, which does no harm.
	if ended := fx.ends.ended(); !slices.Equal(ended, []string{fx.id.ID}) {
		t.Errorf("sessions ended for %v, want the account", ended)
	}

	// The first token stays the only one.
	if _, err := fx.store.MemoryDeletions.ClearDeletion(t.Context(), hashDeleteToken("x"), fixStart); !errors.Is(err, ErrNotFound) {
		t.Errorf("ClearDeletion with the discarded hash = %v, want ErrNotFound", err)
	}

	if _, err := fx.store.MemoryDeletions.ClearDeletion(t.Context(), hashB, fixStart); err != nil {
		t.Errorf("ClearDeletion with the first hash = %v, want it kept", err)
	}
}

func TestDelete_FailingStepsAfterTheQueue(t *testing.T) {
	t.Parallel()

	t.Run("dropping the pending change fails", func(t *testing.T) {
		t.Parallel()

		fx := newDelFixture(t)
		fx.pending.mu.Lock()
		fx.pending.drop = secretError{}
		fx.pending.mu.Unlock()

		w := fx.del(fixPassword)
		if w.Code != http.StatusOK || answerOf(t, w).SessionsEnded == nil || !*answerOf(t, w).SessionsEnded {
			t.Fatalf("answer = %d %s, want 200 with sessions_ended true", w.Code, w.Body.String())
		}

		if !fx.store.Queued(fx.id.ID) || len(fx.notices()) != 1 {
			t.Error("the queue and the notice must stand")
		}

		fx.notLogged(secretText, fixPassword)

		if !strings.Contains(fx.logs.String(), "dropping the pending change failed") {
			t.Errorf("the failure is not logged: %s", fx.logs.String())
		}
	})

	t.Run("ending the sessions fails", func(t *testing.T) {
		t.Parallel()

		fx := newDelFixture(t)
		fx.ends.setErr(secretError{})

		w := fx.del(fixPassword)

		got := answerOf(t, w)
		if w.Code != http.StatusOK || got.SessionsEnded == nil || *got.SessionsEnded {
			t.Fatalf("answer = %d %s, want 200 with sessions_ended false", w.Code, w.Body.String())
		}

		if !got.Due.Equal(fixStart.Add(DefaultDeleteGrace)) {
			t.Errorf("due = %v, want the grace from now", got.Due)
		}

		if !fx.store.Queued(fx.id.ID) || len(fx.notices()) != 1 {
			t.Error("the queue and the notice must stand")
		}

		fx.notLogged(secretText, fixPassword)

		if !strings.Contains(fx.logs.String(), ErrSessionsNotEnded.Error()) {
			t.Errorf("the log lacks the sentinel text: %s", fx.logs.String())
		}
	})

	t.Run("the notice fails to send", func(t *testing.T) {
		t.Parallel()

		fx := newDelFixture(t)
		fx.sender.mu.Lock()
		fx.sender.fail = secretError{}
		fx.sender.mu.Unlock()

		if w := fx.del(fixPassword); w.Code != http.StatusOK {
			t.Fatalf("answer = %d, want 200", w.Code)
		}

		fx.wait()

		if !fx.store.Queued(fx.id.ID) {
			t.Error("a failed send undid the queue")
		}

		// A second request is a 401, so the notice is not retried.
		if w := fx.del(fixPassword); w.Code != http.StatusUnauthorized {
			t.Errorf("repeat = %d, want 401", w.Code)
		}

		if n := len(fx.sender.messages()); n != 1 {
			t.Errorf("%d send attempts, want one", n)
		}

		fx.notLogged(secretText)
	})
}

func TestDelete_Tokens(t *testing.T) {
	t.Parallel()

	a, hashOfA, err := newDeleteToken()
	if err != nil {
		t.Fatalf("newDeleteToken: %v", err)
	}

	b, _, _ := newDeleteToken()

	if a == b {
		t.Error("two tokens are equal")
	}

	// 32 bytes as base64url without padding.
	if len(a) != 43 {
		t.Errorf("token length = %d, want 43", len(a))
	}

	if hashOfA != hashDeleteToken(a) {
		t.Error("the returned hash is not the hash of the token")
	}

	// Only a digest is stored, never the token or a prefix of it.
	want := sha256.Sum256([]byte(deleteTokenDomain + a))
	if hashOfA != TokenHash(want) {
		t.Error("the stored value is not the SHA-256 of the domain and the token")
	}

	if bytes.Contains([]byte(a), hashOfA[:8]) {
		t.Error("the stored value holds the token in clear")
	}

	// The domain separator keeps a revoke token from confirming a mail change.
	if hashDeleteToken(a) == hashEmailToken(a) {
		t.Error("a revoke token and a mail change token hash alike")
	}
}

func TestDelete_Off(t *testing.T) {
	t.Parallel()

	svc, _ := newAccounts(t)
	h, err := New(Config{Accounts: svc, Store: fakeStore{}, CurrentIdentity: session{}.current})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	for name, handler := range map[string]http.Handler{"Delete": h.Delete(), "DeleteRevoke": h.DeleteRevoke()} {
		if w := post(handler, map[string]string{"token": "x"}); w.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", name, w.Code)
		}
	}
}

func TestDelete_WithoutPendingStore(t *testing.T) {
	t.Parallel()

	fx := newDelFixture(t, func(c *Config) {
		c.Pending = nil
		c.ConfirmURL = ""
		c.Texts.Confirm, c.Texts.Taken, c.Texts.Notice = nil, nil, nil
	})

	if w := fx.del(fixPassword); w.Code != http.StatusOK {
		t.Fatalf("answer = %d %s, want 200", w.Code, w.Body.String())
	}
}
