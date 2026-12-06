// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account_test

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/logging"
)

// external is the request of a second step that runs outside the account
// package, with the pending login token in its cookie when token is set.
func (ts *tsFixture) external(token string) (*httptest.ResponseRecorder, *http.Request) {
	ts.t.Helper()

	r := httptest.NewRequestWithContext(ts.t.Context(), http.MethodPost, "/passkey", nil)
	r = r.WithContext(logging.NewContext(r.Context(), ts.logger))
	if token != "" {
		r.AddCookie(&http.Cookie{Name: ts.cookie, Value: token})
	}

	return httptest.NewRecorder(), r
}

// hold runs HoldPendingLogin with token and fails the test unless it holds
// the pending login. It returns the ref and the fresh token.
func (ts *tsFixture) hold(token string) (ref, fresh string) {
	ts.t.Helper()

	w, r := ts.external(token)
	accountID, ref, err := ts.handlers.HoldPendingLogin(w, r)
	if err != nil {
		ts.t.Fatalf("HoldPendingLogin: %v", err)
	}
	if accountID != ts.id.ID {
		ts.t.Fatalf("account id = %q, want %q", accountID, ts.id.ID)
	}

	return ref, ts.wantFresh(w, token)
}

// verifyAs returns a verify function that answers passed and err and counts
// its calls.
func verifyAs(passed bool, err error, calls *int, got *account.Identity) func(context.Context, account.Identity) (bool, error) {
	return func(_ context.Context, id account.Identity) (bool, error) {
		*calls++
		if got != nil {
			*got = id
		}

		return passed, err
	}
}

func TestHandlers_HoldPendingLogin(t *testing.T) {
	t.Parallel()

	t.Run("no cookie", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})

		w, r := ts.external("")
		_, _, err := ts.handlers.HoldPendingLogin(w, r)
		if !errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("err = %v, want ErrInvalidCredentials", err)
		}
		if ts.pendingCookie(w) != nil {
			t.Fatal("a request without a pending login touched the cookie")
		}
	})

	t.Run("a live pending login", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		token := ts.passwordStep()

		ref, fresh := ts.hold(token)
		if raw, err := hex.DecodeString(ref); err != nil || len(raw) != 32 || ref != strings.ToLower(ref) {
			t.Fatalf("ref = %q, want 64 lower case hex digits", ref)
		}
		if strings.Contains(ref, token) || strings.Contains(ref, fresh) {
			t.Fatal("the ref carries a pending token")
		}

		// The token it held is used up, the fresh one carries on.
		w, r := ts.external(token)
		if _, _, err := ts.handlers.HoldPendingLogin(w, r); !errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("replayed token: err = %v, want ErrInvalidCredentials", err)
		}
		ts.wantCleared(w)
		if ok := ts.second(ts.handlers.LoginTOTP(), fresh, ts.code(ts.secret)); ok.Code != http.StatusOK {
			t.Fatalf("TOTP with the fresh token = %d %s, want 200", ok.Code, ok.Body.String())
		}
	})

	t.Run("a hold costs no attempt and keeps the expiry", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		token := ts.passwordStep()

		for range account.PendingAttempts + 2 {
			_, token = ts.hold(token)
		}
		ts.advance(account.PendingLifetime)

		w, r := ts.external(token)
		if _, _, err := ts.handlers.HoldPendingLogin(w, r); !errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("expired: err = %v, want ErrInvalidCredentials", err)
		}
		ts.wantCleared(w)
	})

	t.Run("a failed put back ends the login", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		token := ts.passwordStep()
		failed := errors.New("put failed")
		ts.pending.putErr.Store(&failed)

		w, r := ts.external(token)
		if _, _, err := ts.handlers.HoldPendingLogin(w, r); !errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("err = %v, want ErrInvalidCredentials", err)
		}
		ts.wantCleared(w)
		if strings.Contains(ts.logs.String(), token) {
			t.Fatal("the log carries the pending token")
		}
	})

	t.Run("a failing take is no refusal", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		token := ts.passwordStep()
		failed := errors.New("take failed")
		ts.pending.takeErr.Store(&failed)

		w, r := ts.external(token)
		_, _, err := ts.handlers.HoldPendingLogin(w, r)
		if !errors.Is(err, failed) || errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("err = %v, want the store failure", err)
		}
		if strings.Contains(err.Error(), token) {
			t.Fatal("the error carries the pending token")
		}
		ts.wantCleared(w)
	})
}

func TestHandlers_FinishPendingLogin(t *testing.T) {
	t.Parallel()

	t.Run("a passed second factor", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		ref, _ := ts.hold(ts.passwordStep())

		calls := 0
		var seen account.Identity
		w, r := ts.external("")
		id, err := ts.handlers.FinishPendingLogin(w, r, ref, verifyAs(true, nil, &calls, &seen))
		if err != nil {
			t.Fatalf("err = %v", err)
		}
		if id != ts.id || seen != ts.id || calls != 1 {
			t.Fatalf("identity = %+v, verify saw %+v in %d calls, want %+v once", id, seen, calls, ts.id)
		}
		ts.wantCleared(w)
		if ts.startedCount() != 0 {
			t.Fatal("FinishPendingLogin started a session itself")
		}

		// The ref is single use.
		w, r = ts.external("")
		if _, err := ts.handlers.FinishPendingLogin(w, r, ref, verifyAs(true, nil, &calls, nil)); !errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("replayed ref: err = %v, want ErrInvalidCredentials", err)
		}
		if calls != 1 {
			t.Fatal("verify ran for a used ref")
		}
		ts.wantCleared(w)
	})

	t.Run("a failed second factor costs one attempt", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{burst: 1})
		token := ts.passwordStep()
		budget := account.SecondFactorKey(ts.id.ID)

		calls := 0
		for attempt := 1; attempt <= account.PendingAttempts; attempt++ {
			ref, _ := ts.hold(token)
			w, r := ts.external("")
			_, err := ts.handlers.FinishPendingLogin(w, r, ref, verifyAs(false, nil, &calls, nil))
			if !errors.Is(err, account.ErrInvalidCredentials) {
				t.Fatalf("attempt %d: err = %v, want ErrInvalidCredentials", attempt, err)
			}
			if attempt < account.PendingAttempts {
				token = ts.wantFresh(w, "")
			} else {
				ts.wantCleared(w)
			}
			// Neither peeked nor taken: one token of burst 1 is left.
			if allowed, _ := ts.limiter.Peek(budget); !allowed {
				t.Fatalf("attempt %d took the second factor budget", attempt)
			}
		}
		if calls != account.PendingAttempts {
			t.Fatalf("verify ran %d times, want %d", calls, account.PendingAttempts)
		}
		if ts.startedCount() != 0 {
			t.Fatal("a failed second factor started a session")
		}

		w, r := ts.external(token)
		if _, _, err := ts.handlers.HoldPendingLogin(w, r); !errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("after the last attempt: err = %v, want ErrInvalidCredentials", err)
		}
	})

	t.Run("a spent budget does not stop a passed second factor", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{burst: 1})
		if allowed, _ := ts.limiter.Take(account.SecondFactorKey(ts.id.ID)); !allowed {
			t.Fatal("could not spend the budget")
		}
		ref, _ := ts.hold(ts.passwordStep())

		calls := 0
		w, r := ts.external("")
		if _, err := ts.handlers.FinishPendingLogin(w, r, ref, verifyAs(true, nil, &calls, nil)); err != nil {
			t.Fatalf("err = %v, want none", err)
		}
	})

	t.Run("a failing verify ends the login", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		ref, _ := ts.hold(ts.passwordStep())
		puts := ts.pending.puts.Load()
		failed := errors.New("credential store failed")

		calls := 0
		w, r := ts.external("")
		_, err := ts.handlers.FinishPendingLogin(w, r, ref, verifyAs(true, failed, &calls, nil))
		if !errors.Is(err, failed) || errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("err = %v, want the verify failure", err)
		}
		ts.wantCleared(w)
		if ts.pending.puts.Load() != puts {
			t.Fatal("a failed verify put the pending login back")
		}
	})

	t.Run("an expired pending login", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		ref, _ := ts.hold(ts.passwordStep())
		ts.advance(account.PendingLifetime)

		calls := 0
		w, r := ts.external("")
		if _, err := ts.handlers.FinishPendingLogin(w, r, ref, verifyAs(true, nil, &calls, nil)); !errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("err = %v, want ErrInvalidCredentials", err)
		}
		if calls != 0 {
			t.Fatal("verify ran for an expired pending login")
		}
		ts.wantCleared(w)
	})

	t.Run("a password changed between hold and finish", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		ref, _ := ts.hold(ts.passwordStep())

		rec, err := ts.store.FindByLogin(t.Context(), hLogin)
		if err != nil {
			t.Fatalf("find: %v", err)
		}
		if err := ts.store.SetPasswordHash(t.Context(), rec.ID, rec.PasswordHash, account.FakeHashOf(hNewPassword, 64*1024, 3, 4)); err != nil {
			t.Fatalf("SetPasswordHash: %v", err)
		}

		calls := 0
		w, r := ts.external("")
		if _, err := ts.handlers.FinishPendingLogin(w, r, ref, verifyAs(true, nil, &calls, nil)); !errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("err = %v, want ErrInvalidCredentials", err)
		}
		if calls != 0 {
			t.Fatal("verify ran after the password changed")
		}
		ts.wantCleared(w)
	})

	t.Run("a malformed ref", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		token := ts.passwordStep()
		ref, _ := ts.hold(token)

		for _, bad := range []string{"", "zz", strings.ToUpper(ref), ref + "0", token} {
			calls := 0
			w, r := ts.external("")
			if _, err := ts.handlers.FinishPendingLogin(w, r, bad, verifyAs(true, nil, &calls, nil)); !errors.Is(err, account.ErrInvalidCredentials) {
				t.Fatalf("ref %q: err = %v, want ErrInvalidCredentials", bad, err)
			}
			if calls != 0 {
				t.Fatalf("ref %q: verify ran", bad)
			}
		}
	})
}
