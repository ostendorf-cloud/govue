// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/api"
)

func TestDeleteRevoke(t *testing.T) {
	t.Parallel()

	fx := newDelFixture(t)
	token := fx.queue()

	w := fx.revoke(token)
	if w.Code != http.StatusOK {
		t.Fatalf("answer = %d %s, want 200", w.Code, w.Body.String())
	}

	if got := answerOf(t, w); got.SessionsEnded == nil || !*got.SessionsEnded {
		t.Errorf("sessions_ended = %v, want true", got.SessionsEnded)
	}

	if fx.store.Queued(fx.id.ID) {
		t.Error("the account is still queued")
	}

	// One end at the deletion and one at the revocation, both for the account.
	if ended := fx.ends.ended(); !slices.Equal(ended, []string{fx.id.ID, fx.id.ID}) {
		t.Errorf("sessions ended for %v, want the account twice", ended)
	}

	if got := w.Header().Get("Set-Cookie"); got != "" {
		t.Errorf("the revoke set a cookie: %q", got)
	}

	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}

	// The account signs in again: the session lookup finds it, and it needs a
	// new session, since the old ones are gone.
	if _, ok, _ := fx.h.current(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)); !ok {
		t.Error("the account is still refused after the revoke")
	}

	// The token is single use.
	again := fx.revoke(token)
	if again.Code != http.StatusBadRequest || code(t, again) != CodeTokenInvalid {
		t.Errorf("second revoke = %d %q, want 400 %q", again.Code, code(t, again), CodeTokenInvalid)
	}

	// The account can ask again and gets a new token.
	if w := fx.del(fixPassword); w.Code != http.StatusOK {
		t.Fatalf("new deletion = %d, want 200", w.Code)
	}

	fx.notLogged(token, fixPassword)
}

func TestDeleteRevoke_NeedsNoSession(t *testing.T) {
	t.Parallel()

	fx := newDelFixture(t)
	token := fx.queue()

	// The account is queued, so the fixture's lookup answers no session, and
	// the revoke works anyway.
	if _, ok, _ := fx.h.current(httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)); ok {
		t.Fatal("the fixture still has a session")
	}

	if w := fx.revoke(token); w.Code != http.StatusOK {
		t.Errorf("answer = %d, want 200", w.Code)
	}
}

func TestDeleteRevoke_Refusals(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		do       func(fx *delFixture, token string) *httptest.ResponseRecorder
		wantCode int
		wantErr  string
	}{
		{
			name: "wrong method",
			do: func(fx *delFixture, _ string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				fx.h.DeleteRevoke().ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/revoke", nil))

				return w
			},
			wantCode: http.StatusMethodNotAllowed,
			wantErr:  "method_not_allowed",
		},
		{
			name: "cross origin",
			do: func(fx *delFixture, token string) *httptest.ResponseRecorder {
				return post(fx.h.DeleteRevoke(), map[string]string{"token": token},
					func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") })
			},
			wantCode: http.StatusForbidden,
			wantErr:  api.CodePermissionDenied,
		},
		{
			name: "wrong content type",
			do: func(fx *delFixture, token string) *httptest.ResponseRecorder {
				return post(fx.h.DeleteRevoke(), `{"token":"`+token+`"}`,
					func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") })
			},
			wantCode: http.StatusUnsupportedMediaType,
			wantErr:  api.CodeUnsupportedMediaType,
		},
		{
			name: "unknown field",
			do: func(fx *delFixture, token string) *httptest.ResponseRecorder {
				return post(fx.h.DeleteRevoke(), `{"token":"`+token+`","extra":1}`)
			},
			wantCode: http.StatusBadRequest,
			wantErr:  api.CodeInvalidArgument,
		},
		{
			name:     "unknown token",
			do:       func(fx *delFixture, _ string) *httptest.ResponseRecorder { return fx.revoke("not-a-token") },
			wantCode: http.StatusBadRequest,
			wantErr:  CodeTokenInvalid,
		},
		{
			name:     "empty token",
			do:       func(fx *delFixture, _ string) *httptest.ResponseRecorder { return fx.revoke("") },
			wantCode: http.StatusBadRequest,
			wantErr:  CodeTokenInvalid,
		},
		{
			name: "the token of a mail change",
			do: func(fx *delFixture, _ string) *httptest.ResponseRecorder {
				// A token of the mail change, with a live record, is no revoke
				// token: the hashes of the two kinds differ.
				_ = fx.pending.Put(t.Context(), hashEmailToken("mail-change-token"), Change{
					AccountID: fx.id.ID, Expires: fixStart.Add(time.Hour),
				})

				return fx.revoke("mail-change-token")
			},
			wantCode: http.StatusBadRequest,
			wantErr:  CodeTokenInvalid,
		},
		{
			name: "late token",
			do: func(fx *delFixture, token string) *httptest.ResponseRecorder {
				fx.clock.advance(DefaultDeleteGrace)

				return fx.revoke(token)
			},
			wantCode: http.StatusBadRequest,
			wantErr:  CodeTokenInvalid,
		},
		{
			name: "store failure",
			do: func(fx *delFixture, token string) *httptest.ResponseRecorder {
				fx.store.setClearErr(errFake)

				return fx.revoke(token)
			},
			wantCode: http.StatusInternalServerError,
			wantErr:  api.CodeInternal,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fx := newDelFixture(t)
			token := fx.queue()

			endsBefore := len(fx.ends.ended())

			w := tt.do(fx, token)
			if w.Code != tt.wantCode || code(t, w) != tt.wantErr {
				t.Fatalf("answer = %d %q (%s), want %d %q", w.Code, code(t, w), w.Body.String(), tt.wantCode, tt.wantErr)
			}

			if strings.Contains(w.Body.String(), "marker-cause-text") {
				t.Errorf("the answer holds the cause: %s", w.Body.String())
			}

			if !fx.store.Queued(fx.id.ID) {
				t.Error("a refused revoke un-queued the account")
			}

			if got := len(fx.ends.ended()); got != endsBefore {
				t.Errorf("a refused revoke ended sessions (%d calls, want %d)", got, endsBefore)
			}
		})
	}
}

// A store failure leaves the token intact: the same link works on a retry.
func TestDeleteRevoke_StoreFailureKeepsTheToken(t *testing.T) {
	t.Parallel()

	fx := newDelFixture(t)
	token := fx.queue()

	fx.store.setClearErr(errFake)

	if w := fx.revoke(token); w.Code != http.StatusInternalServerError {
		t.Fatalf("answer = %d, want 500", w.Code)
	}

	fx.store.setClearErr(nil)

	if w := fx.revoke(token); w.Code != http.StatusOK {
		t.Errorf("retry = %d, want 200", w.Code)
	}
}

// A revoke after the due time finds the account for the job, which removes it.
func TestDeleteRevoke_AfterTheDueTime(t *testing.T) {
	t.Parallel()

	fx := newDelFixture(t)
	token := fx.queue()

	fx.clock.advance(DefaultDeleteGrace)

	if w := fx.revoke(token); w.Code != http.StatusBadRequest || code(t, w) != CodeTokenInvalid {
		t.Fatalf("late revoke = %d %q, want 400 %q", w.Code, code(t, w), CodeTokenInvalid)
	}

	ids, err := fx.store.ClaimDeletions(t.Context(), fx.clock.Now(), 10, time.Minute)
	if err != nil || !slices.Equal(ids, []string{fx.id.ID}) {
		t.Errorf("claim = %v %v, want the account", ids, err)
	}
}

func TestDeleteRevoke_EndingTheSessionsFails(t *testing.T) {
	t.Parallel()

	fx := newDelFixture(t)
	token := fx.queue()

	fx.ends.setErr(secretError{})

	w := fx.revoke(token)

	got := answerOf(t, w)
	if w.Code != http.StatusOK || got.SessionsEnded == nil || *got.SessionsEnded {
		t.Fatalf("answer = %d %s, want 200 with sessions_ended false", w.Code, w.Body.String())
	}

	// The revocation stands.
	if fx.store.Queued(fx.id.ID) {
		t.Error("the account is still queued")
	}

	fx.notLogged(secretText, token)

	if !strings.Contains(fx.logs.String(), ErrSessionsNotEnded.Error()) {
		t.Errorf("the log lacks the sentinel text: %s", fx.logs.String())
	}
}
