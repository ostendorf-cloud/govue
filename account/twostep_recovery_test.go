// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account_test

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
)

// recoveryUses records the calls of OnRecoveryCodeUsed.
type recoveryUses struct {
	mu   sync.Mutex
	left []int
}

func (u *recoveryUses) add(_ account.Identity, left int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.left = append(u.left, left)
}

func (u *recoveryUses) all() []int {
	u.mu.Lock()
	defer u.mu.Unlock()

	return append([]int(nil), u.left...)
}

// wantNoPending fails the test unless the pending store is empty.
func (ts *tsFixture) wantNoPending() {
	ts.t.Helper()

	if n := ts.pending.Len(); n != 0 {
		ts.t.Fatalf("pending logins left = %d, want 0", n)
	}
}

// codesLeft is how many recovery codes the store holds for the account.
func (ts *tsFixture) codesLeft() int {
	ts.t.Helper()

	n, err := ts.recovery.RecoveryCodesLeft(ts.t.Context(), ts.id.ID)
	if err != nil {
		ts.t.Fatalf("RecoveryCodesLeft: %v", err)
	}

	return n
}

func TestHandlers_VerifyRecoveryLogin(t *testing.T) {
	t.Parallel()

	t.Run("a right code ends the sessions and checks after the end", func(t *testing.T) {
		t.Parallel()
		var (
			ts      *tsFixture
			uses    recoveryUses
			endedAt time.Time
		)
		ts = newTSFixture(t, tsOptions{
			afterEnd: func(string) {
				endedAt = ts.now()
				ts.advance(time.Second)
			},
			onRecoveryUsed: uses.add,
		})
		codes := ts.recoveryCodes()

		step, err := ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, codes[0])
		if err != nil {
			t.Fatalf("VerifyRecoveryLogin: %v", err)
		}
		if step.Identity != ts.id || step.RecoveryCodesLeft != account.RecoveryCodeCount-1 {
			t.Fatalf("step = %+v, want %+v with %d left", step, ts.id, account.RecoveryCodeCount-1)
		}
		if endedAt.IsZero() || !step.CheckedAt.After(endedAt) {
			t.Fatalf("checked at %v, sessions ended at %v, want the check after the end", step.CheckedAt, endedAt)
		}
		if ts.endedCount() != 1 || ts.startedCount() != 0 {
			t.Fatalf("ended %d, started %d, want 1 and 0", ts.endedCount(), ts.startedCount())
		}
		if got := uses.all(); len(got) != 1 || got[0] != account.RecoveryCodeCount-1 {
			t.Fatalf("OnRecoveryCodeUsed calls = %v, want one with %d left", got, account.RecoveryCodeCount-1)
		}
		ts.wantNoPending()
	})

	t.Run("a failed count reports -1", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		codes := ts.recoveryCodes()
		ts.recovery.leftErr = errors.New("count failed")

		step, err := ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, codes[0])
		if err != nil || step.RecoveryCodesLeft != -1 {
			t.Fatalf("step = %+v, %v, want -1 left", step, err)
		}
	})

	t.Run("every refusal is the one unwrapped error", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name     string
			login    string
			password string
			code     func(codes []string) string
		}{
			{"wrong password", hLogin, "fake-wrong-password", func(c []string) string { return c[0] }},
			{"unknown login", "nobody@example.com", hPassword, func(c []string) string { return c[0] }},
			{"wrong code", hLogin, hPassword, func([]string) string { return "AAAA-BBBB-CCCC-DDDD" }},
			{"malformed code", hLogin, hPassword, func([]string) string { return "x" }},
			{"empty code", hLogin, hPassword, func([]string) string { return "" }},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				var uses recoveryUses
				ts := newTSFixture(t, tsOptions{onRecoveryUsed: uses.add})
				codes := ts.recoveryCodes()

				_, err := ts.handlers.VerifyRecoveryLogin(t.Context(), tc.login, tc.password, tc.code(codes))
				if err != account.ErrInvalidCredentials { //nolint:errorlint // the refusal is unwrapped by contract
					t.Fatalf("err = %v, want ErrInvalidCredentials unwrapped", err)
				}
				if left := ts.codesLeft(); left != account.RecoveryCodeCount {
					t.Fatalf("codes left = %d, want %d", left, account.RecoveryCodeCount)
				}
				if ts.endedCount() != 0 || len(uses.all()) != 0 {
					t.Fatal("a refusal ended the sessions or reported a used code")
				}
				ts.wantNoPending()
			})
		}
	})

	t.Run("a spent code is refused", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		codes := ts.recoveryCodes()

		if _, err := ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, codes[0]); err != nil {
			t.Fatalf("first use: %v", err)
		}
		_, err := ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, codes[0])
		if !errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("second use: err = %v, want ErrInvalidCredentials", err)
		}
		if left := ts.codesLeft(); left != account.RecoveryCodeCount-1 {
			t.Fatalf("codes left = %d, want %d", left, account.RecoveryCodeCount-1)
		}
		ts.wantNoPending()
	})

	t.Run("an account without a second factor is refused", func(t *testing.T) {
		t.Parallel()

		for _, passwordOnly := range []bool{false, true} {
			ts := newTSFixture(t, tsOptions{noRegister: true, passwordOnly: passwordOnly})
			ts.signUp(hLogin, hPassword)

			_, err := ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, "AAAA-BBBB-CCCC-DDDD")
			if err != account.ErrInvalidCredentials { //nolint:errorlint // the refusal is unwrapped by contract
				t.Fatalf("password only %v: err = %v, want ErrInvalidCredentials unwrapped", passwordOnly, err)
			}
			if ts.startedCount() != 0 || ts.endedCount() != 0 {
				t.Fatalf("password only %v: a refusal started or ended a session", passwordOnly)
			}
			ts.wantNoPending()
		}
	})

	t.Run("without a recovery store it does no work", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{noRecovery: true})
		ts.derivations.Store(0)

		_, err := ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, "AAAA-BBBB-CCCC-DDDD")
		if !errors.Is(err, account.ErrRecoveryNotConfigured) {
			t.Fatalf("err = %v, want ErrRecoveryNotConfigured", err)
		}
		if n := ts.derivations.Load(); n != 0 {
			t.Fatalf("derivations = %d, want 0", n)
		}
		ts.wantNoPending()
	})

	t.Run("a password change before the second look refuses the sign in", func(t *testing.T) {
		t.Parallel()
		var ts *tsFixture
		ts = newTSFixture(t, tsOptions{afterEnd: func(id string) {
			rec, err := ts.store.FindByLogin(t.Context(), hLogin)
			if err != nil {
				t.Errorf("find: %v", err)

				return
			}
			if err := ts.store.SetPasswordHash(t.Context(), id, rec.PasswordHash, "fake-changed-hash"); err != nil {
				t.Errorf("SetPasswordHash: %v", err)
			}
		}})
		codes := ts.recoveryCodes()

		_, err := ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, codes[0])
		if err != account.ErrInvalidCredentials { //nolint:errorlint // the refusal is unwrapped by contract
			t.Fatalf("err = %v, want ErrInvalidCredentials unwrapped", err)
		}
		if left := ts.codesLeft(); left != account.RecoveryCodeCount-1 {
			t.Fatalf("codes left = %d, want the code used up", left)
		}
		if !strings.Contains(ts.logs.String(), "the account changed before the sign in") {
			t.Fatal("the changed account was not logged")
		}
		ts.wantNoPending()
	})

	t.Run("a failed end of the sessions is a failure and uses the code", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		codes := ts.recoveryCodes()
		ts.endAllErr = errors.New("end failed")

		_, err := ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, codes[0])
		if err == nil || errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("err = %v, want a failure", err)
		}
		if left := ts.codesLeft(); left != account.RecoveryCodeCount-1 {
			t.Fatalf("codes left = %d, want the code used up", left)
		}
		ts.wantNoPending()
	})

	t.Run("no code or password reaches the log", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{})
		codes := ts.recoveryCodes()

		_, _ = ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, "AAAA-BBBB-CCCC-DDDD")
		_, _ = ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, codes[0])
		for _, secret := range []string{"AAAA-BBBB-CCCC-DDDD", codes[0], hPassword} {
			if strings.Contains(ts.logs.String(), secret) {
				t.Fatalf("the log holds %q", secret)
			}
		}
	})
}

func TestHandlers_VerifyRecoveryLogin_accountLimiter(t *testing.T) {
	t.Parallel()

	t.Run("a wrong code takes one token, then the budget refuses before the code", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{burst: 1})
		codes := ts.recoveryCodes()

		if _, err := ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, "AAAA-BBBB-CCCC-DDDD"); !errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("wrong code: err = %v, want ErrInvalidCredentials", err)
		}

		_, err := ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, codes[0])
		var tooMany *account.TooManyAttemptsError
		if !errors.As(err, &tooMany) || tooMany.RetryAfter <= 0 {
			t.Fatalf("over budget: err = %v, want a TooManyAttemptsError with a wait", err)
		}
		if left := ts.codesLeft(); left != account.RecoveryCodeCount {
			t.Fatalf("codes left = %d, want the code unused", left)
		}
		if ts.endedCount() != 0 {
			t.Fatal("a refused peek ended the sessions")
		}
		ts.wantNoPending()

		ts.advance(time.Minute)
		if _, err := ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, codes[0]); err != nil {
			t.Fatalf("after the refill: %v", err)
		}
	})

	t.Run("a right code and a wrong password take no token", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{burst: 1})
		codes := ts.recoveryCodes()

		if _, err := ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, "fake-wrong-password", codes[0]); !errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("wrong password: err = %v, want ErrInvalidCredentials", err)
		}
		if _, err := ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, codes[0]); err != nil {
			t.Fatalf("right code: %v", err)
		}
		if allowed, _ := ts.limiter.Peek(account.SecondFactorKey(ts.id.ID)); !allowed {
			t.Fatal("a right code or a wrong password took a token of the budget")
		}
	})

	t.Run("a wrong code on the cookie step uses the budget of the bearer path", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{burst: 1})
		codes := ts.recoveryCodes()
		token := ts.passwordStep()

		if w := ts.second(ts.handlers.LoginTOTP(), token, wrongCode(ts.code(ts.secret))); w.Code != http.StatusUnauthorized {
			t.Fatalf("wrong TOTP code = %d, want 401", w.Code)
		}

		_, err := ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, codes[0])
		var tooMany *account.TooManyAttemptsError
		if !errors.As(err, &tooMany) {
			t.Fatalf("err = %v, want a TooManyAttemptsError", err)
		}
	})

	t.Run("a wrong code on the bearer path uses the budget of the cookie step", func(t *testing.T) {
		t.Parallel()
		ts := newTSFixture(t, tsOptions{burst: 1})
		codes := ts.recoveryCodes()

		if _, err := ts.handlers.VerifyRecoveryLogin(t.Context(), hLogin, hPassword, "AAAA-BBBB-CCCC-DDDD"); !errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("wrong code: err = %v, want ErrInvalidCredentials", err)
		}

		token := ts.passwordStep()
		if w := ts.second(ts.handlers.LoginRecovery(), token, codes[0]); w.Code != http.StatusTooManyRequests {
			t.Fatalf("cookie step after a wrong bearer code = %d, want 429", w.Code)
		}
	})
}
