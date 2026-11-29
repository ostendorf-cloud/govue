// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

func TestWrongPasswordKey(t *testing.T) {
	t.Parallel()

	t.Run("hex SHA-256 that hides the id", func(t *testing.T) {
		t.Parallel()

		const id = "fake-account-id-7"

		key := account.WrongPasswordKey(id)
		if len(key) != hex.EncodedLen(sha256.Size) {
			t.Fatalf("key %q has %d characters, want %d", key, len(key), hex.EncodedLen(sha256.Size))
		}
		if _, err := hex.DecodeString(key); err != nil {
			t.Errorf("key %q is not hex: %v", key, err)
		}
		if key == id {
			t.Error("the key is the raw id")
		}
		if bare := sha256.Sum256([]byte(id)); key == hex.EncodeToString(bare[:]) {
			t.Error("the key is the SHA-256 of the id alone, so the domain separator is missing")
		}
	})

	t.Run("deterministic and one key per id", func(t *testing.T) {
		t.Parallel()

		ids := []string{"", "1", "2", "10", "fake-a", "fake-b", "fake-a\x00"}
		seen := map[string]string{}
		for _, id := range ids {
			key := account.WrongPasswordKey(id)
			if again := account.WrongPasswordKey(id); again != key {
				t.Errorf("key of %q changed between calls", id)
			}
			if other, dup := seen[key]; dup {
				t.Errorf("ids %q and %q share the key %q", other, id, key)
			}
			seen[key] = id
		}
	})
}

// limitFixture is a handler fixture with an account limiter on the fixture's
// clock, a confirmed account and the session of that account.
type limitFixture struct {
	*hFixture

	limiter *ratelimit.Limiter
	id      account.Identity
}

func newLimitFixture(t *testing.T, burst int) *limitFixture {
	t.Helper()

	var f *hFixture

	lim := ratelimit.New(burst, time.Hour, 100)
	lim.Now = func() time.Time { return f.now() }

	f = newHFixture(t, func(cfg *account.HandlerConfig) { cfg.AccountLimiter = lim })
	f.register()

	rec, err := f.store.FindByLogin(t.Context(), hLogin)
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	id := account.Identity{ID: rec.ID, Login: rec.Login}
	f.setCurrent(id, true)

	return &limitFixture{hFixture: f, limiter: lim, id: id}
}

func (f *limitFixture) change(current, next string, mods ...func(*http.Request)) *httptest.ResponseRecorder {
	f.t.Helper()

	body := asJSON(f.t, map[string]string{"current_password": current, "new_password": next})

	return f.post(f.handlers.ChangePassword(), body, mods...)
}

func TestHandlerChangePassword_accountLimiter(t *testing.T) {
	t.Parallel()

	t.Run("wrong passwords spend the budget, then 429 before any derivation", func(t *testing.T) {
		t.Parallel()

		f := newLimitFixture(t, 2)

		for i := range 2 {
			if w := f.change(hWrong, hNewPassword); w.Code != http.StatusForbidden {
				t.Fatalf("wrong attempt %d = %d %s, want 403", i+1, w.Code, w.Body.String())
			}
		}

		derived := f.derivations.Load()

		// The right password is refused too: the budget is empty, and the
		// answer must not tell whether the password was right.
		w := f.change(hPassword, hNewPassword)
		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("attempt over budget = %d %s, want 429", w.Code, w.Body.String())
		}
		if got := readError(t, w).Error.Code; got != api.CodeTooManyRequests {
			t.Errorf("code = %q, want %q", got, api.CodeTooManyRequests)
		}
		seconds, err := strconv.Atoi(w.Header().Get("Retry-After"))
		if err != nil || seconds < 1 {
			t.Errorf("Retry-After = %q, want a positive number of seconds", w.Header().Get("Retry-After"))
		}
		if got := f.derivations.Load(); got != derived {
			t.Errorf("a refused attempt ran %d derivations, want none", got-derived)
		}
		if f.endedCount() != 0 {
			t.Error("a refused attempt ended sessions")
		}

		// The refused attempt spent nothing: after one refill period the
		// right password goes through.
		f.advance(time.Hour)

		if w := f.change(hPassword, hNewPassword); w.Code != http.StatusOK {
			t.Fatalf("right password after the refill = %d %s, want 200", w.Code, w.Body.String())
		}
	})

	t.Run("a right password spends nothing", func(t *testing.T) {
		t.Parallel()

		f := newLimitFixture(t, 1)

		if w := f.change(hPassword, hNewPassword); w.Code != http.StatusOK {
			t.Fatalf("right password = %d %s, want 200", w.Code, w.Body.String())
		}
		if got := f.limiter.Len(); got != 0 {
			t.Errorf("the limiter tracks %d keys after a right password, want 0", got)
		}

		// The one token is still there for a wrong attempt, and gone after it.
		if w := f.change(hWrong, hPassword); w.Code != http.StatusForbidden {
			t.Fatalf("wrong attempt after a right one = %d %s, want 403", w.Code, w.Body.String())
		}
		if w := f.change(hWrong, hPassword); w.Code != http.StatusTooManyRequests {
			t.Fatalf("second wrong attempt = %d %s, want 429", w.Code, w.Body.String())
		}
	})

	t.Run("only a wrong password spends", func(t *testing.T) {
		t.Parallel()

		busyCtx, cancel := context.WithCancel(t.Context())
		cancel()

		tests := []struct {
			name     string
			current  string
			next     string
			mod      func(*http.Request)
			wantCode int
		}{
			{"new password too short", hPassword, "fake-short", nil, http.StatusBadRequest},
			{"hashing busy", hPassword, hNewPassword, func(r *http.Request) { *r = *r.WithContext(busyCtx) }, http.StatusServiceUnavailable},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				f := newLimitFixture(t, 1)

				var mods []func(*http.Request)
				if tt.mod != nil {
					mods = append(mods, tt.mod)
				}

				if w := f.change(tt.current, tt.next, mods...); w.Code != tt.wantCode {
					t.Fatalf("answer = %d %s, want %d", w.Code, w.Body.String(), tt.wantCode)
				}
				if got := f.limiter.Len(); got != 0 {
					t.Errorf("the limiter tracks %d keys, want 0: nothing was a wrong password", got)
				}
			})
		}
	})

	t.Run("the budget is per account", func(t *testing.T) {
		t.Parallel()

		f := newLimitFixture(t, 1)

		if w := f.change(hWrong, hNewPassword); w.Code != http.StatusForbidden {
			t.Fatalf("wrong attempt = %d, want 403", w.Code)
		}
		if ok, _ := f.limiter.Peek(account.WrongPasswordKey(f.id.ID)); ok {
			t.Error("the account kept its budget after a wrong password")
		}
		if ok, _ := f.limiter.Peek(account.WrongPasswordKey("fake-other-account")); !ok {
			t.Error("another account lost its budget")
		}
	})

	t.Run("nil limiter keeps today's behaviour", func(t *testing.T) {
		t.Parallel()

		f := newHFixture(t, nil)
		f.register()
		rec, err := f.store.FindByLogin(t.Context(), hLogin)
		if err != nil {
			t.Fatalf("find: %v", err)
		}
		f.setCurrent(account.Identity{ID: rec.ID, Login: rec.Login}, true)

		for i := range 20 {
			w := f.post(f.handlers.ChangePassword(),
				asJSON(t, map[string]string{"current_password": hWrong, "new_password": hNewPassword}))
			if w.Code != http.StatusForbidden {
				t.Fatalf("wrong attempt %d = %d %s, want 403", i+1, w.Code, w.Body.String())
			}
		}
	})
}
