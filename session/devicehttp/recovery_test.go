// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package devicehttp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/session/devicehttp"
)

// A fake recovery code. It is nobody's code.
const recoveryOK = "FAKE-RCVR-CODE-ONE1"

// recoveryFixture is the fixture with VerifyRecovery set. By default the
// callback accepts recoveryOK for account A, ends every session of A, lets a
// second pass and returns the time after the end, as account does.
type recoveryFixture struct {
	*fixture

	mu    sync.Mutex
	calls int
	fn    func(ctx context.Context, c devicehttp.Credentials) (devicehttp.RecoveryResult, error)
}

func newRecoveryFixture(t *testing.T) *recoveryFixture {
	t.Helper()
	rf := &recoveryFixture{}
	rf.fixture = newFixture(t, func(c *devicehttp.HandlerConfig) { c.VerifyRecovery = rf.verify })
	return rf
}

func (rf *recoveryFixture) verify(ctx context.Context, c devicehttp.Credentials) (devicehttp.RecoveryResult, error) {
	rf.mu.Lock()
	rf.calls++
	fn := rf.fn
	rf.mu.Unlock()
	if fn != nil {
		return fn(ctx, c)
	}
	if c.Login != loginA || c.Password != passwordA || c.RecoveryCode != recoveryOK || c.Code != "" {
		return devicehttp.RecoveryResult{}, devicehttp.ErrInvalidCredentials
	}
	if err := rf.manager.EndAll(ctx, subjectA); err != nil {
		return devicehttp.RecoveryResult{}, err
	}
	rf.clock.Add(time.Second)
	return devicehttp.RecoveryResult{Subject: subjectA, CheckedAt: rf.clock.Now(), CodesLeft: 9}, nil
}

func (rf *recoveryFixture) recoveryCalls() int {
	rf.mu.Lock()
	defer rf.mu.Unlock()
	return rf.calls
}

func (rf *recoveryFixture) setFn(fn func(ctx context.Context, c devicehttp.Credentials) (devicehttp.RecoveryResult, error)) {
	rf.mu.Lock()
	defer rf.mu.Unlock()
	rf.fn = fn
}

func recoveryCredsA() map[string]string {
	return map[string]string{"login": loginA, "password": passwordA, "recovery_code": recoveryOK}
}

// codesLeft reads recovery_codes_left from an issue body and reports whether
// the key is there at all.
func codesLeft(t *testing.T, body []byte) (int, bool) {
	t.Helper()
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(body, &keys); err != nil {
		t.Fatalf("body %s: %v", body, err)
	}
	raw, ok := keys["recovery_codes_left"]
	if !ok {
		return 0, false
	}
	var n int
	if err := json.Unmarshal(raw, &n); err != nil {
		t.Fatalf("recovery_codes_left %s: %v", raw, err)
	}
	return n, true
}

func TestIssueWithARecoveryCodeEndsTheOldDevicesAndIssuesANewOne(t *testing.T) {
	t.Parallel()
	rf := newRecoveryFixture(t)
	old := rf.issue(credsA(), "Old phone")
	verifies := rf.verifyCount()

	rf.clock.Add(time.Minute)
	body := recoveryCredsA()
	body["device_name"] = "New phone"
	w := rf.do(http.MethodPost, "/auth/token", body)
	wantStatus(t, w, http.StatusCreated)
	wantNoStore(t, w)

	var res devicehttp.TokenResult
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Token == "" {
		t.Fatalf("body = %s, err %v", w.Body.String(), err)
	}
	d, err := rf.manager.AuthenticateDevice(t.Context(), res.Token)
	if err != nil || d.Subject != subjectA || d.Name != "New phone" {
		t.Fatalf("new device = %+v, err %v", d, err)
	}
	if _, err := rf.manager.AuthenticateDevice(t.Context(), old.Token); err == nil {
		t.Error("the device of before the recovery still authenticates")
	}
	if n, ok := codesLeft(t, w.Body.Bytes()); !ok || n != 9 {
		t.Errorf("recovery_codes_left = %d, present %v, want 9", n, ok)
	}
	if rf.verifyCount() != verifies {
		t.Error("a recovery issue called VerifyCredentials")
	}
	if rf.recoveryCalls() != 1 {
		t.Errorf("VerifyRecovery calls = %d, want 1", rf.recoveryCalls())
	}
}

func TestIssueRecoveryCodesLeftKeepsZeroAndUnknownApart(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		left int
		want int
	}{
		{"none left", 0, 0},
		{"some left", 4, 4},
		{"unknown", -1, -1},
		{"below unknown", -7, -1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rf := newRecoveryFixture(t)
			rf.setFn(func(ctx context.Context, _ devicehttp.Credentials) (devicehttp.RecoveryResult, error) {
				rf.clock.Add(time.Second)
				return devicehttp.RecoveryResult{Subject: subjectA, CheckedAt: rf.clock.Now(), CodesLeft: tc.left}, nil
			})
			w := rf.do(http.MethodPost, "/auth/token", recoveryCredsA())
			wantStatus(t, w, http.StatusCreated)
			if n, ok := codesLeft(t, w.Body.Bytes()); !ok || n != tc.want {
				t.Errorf("recovery_codes_left = %d, present %v, want %d", n, ok, tc.want)
			}
		})
	}

	// An issue without a recovery code never carries the key.
	rf := newRecoveryFixture(t)
	w := rf.do(http.MethodPost, "/auth/token", credsA())
	wantStatus(t, w, http.StatusCreated)
	if _, ok := codesLeft(t, w.Body.Bytes()); ok {
		t.Errorf("a password issue carries recovery_codes_left: %s", w.Body.String())
	}
}

func TestIssueRefusesARecoveryCodeItCannotRoute(t *testing.T) {
	t.Parallel()

	// Both factors in one body: refused before either callback runs.
	rf := newRecoveryFixture(t)
	body := recoveryCredsA()
	body["code"] = codeOK
	w := rf.do(http.MethodPost, "/auth/token", body)
	wantStatus(t, w, http.StatusBadRequest)
	wantNoStore(t, w)
	if rf.recoveryCalls() != 0 || rf.verifyCount() != 0 {
		t.Error("a body with both codes reached a callback")
	}

	// Without VerifyRecovery a recovery code is refused and never handed to
	// VerifyCredentials, which would ignore it and accept the password.
	f := newFixture(t, nil)
	f.verifyFn = func(context.Context, devicehttp.Credentials) (string, error) { return subjectA, nil }
	w = f.do(http.MethodPost, "/auth/token", recoveryCredsA())
	wantStatus(t, w, http.StatusBadRequest)
	if f.verifyCount() != 0 {
		t.Error("a recovery code reached VerifyCredentials")
	}
	if devices, _ := f.manager.ListDevices(t.Context(), subjectA); len(devices) != 0 {
		t.Fatalf("a refused recovery issue left %d devices", len(devices))
	}
}

func TestIssueRefusesACheckTimeOutsideTheRecoveryCall(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		checkedAt func(start, end time.Time) time.Time
	}{
		{"zero", func(time.Time, time.Time) time.Time { return time.Time{} }},
		{"before the call", func(start, _ time.Time) time.Time { return start.Add(-time.Nanosecond) }},
		{"after the call", func(_, end time.Time) time.Time { return end.Add(time.Nanosecond) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rf := newRecoveryFixture(t)
			rf.setFn(func(ctx context.Context, _ devicehttp.Credentials) (devicehttp.RecoveryResult, error) {
				start := rf.clock.Now()
				rf.clock.Add(time.Second)
				return devicehttp.RecoveryResult{Subject: subjectA, CheckedAt: tc.checkedAt(start, rf.clock.Now())}, nil
			})
			w := rf.do(http.MethodPost, "/auth/token", recoveryCredsA())
			wantStatus(t, w, http.StatusInternalServerError)
			if got := errorCode(t, w); got != api.CodeInternal {
				t.Errorf("code = %q", got)
			}
			if devices, _ := rf.manager.ListDevices(t.Context(), subjectA); len(devices) != 0 {
				t.Fatalf("a refused check time left %d devices", len(devices))
			}
		})
	}
}

// The callback ends every session, which stamps the device store. A check time
// taken before that end, or at the same instant, is stale, so the callback
// must take it after the end.
func TestIssueWithARecoveryCheckTimeNotAfterTheEndIsStale(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		after time.Duration
	}{
		{"taken before the end", -time.Second},
		{"taken at the end", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rf := newRecoveryFixture(t)
			rf.setFn(func(ctx context.Context, _ devicehttp.Credentials) (devicehttp.RecoveryResult, error) {
				rf.clock.Add(time.Second)
				if err := rf.manager.EndAll(ctx, subjectA); err != nil {
					return devicehttp.RecoveryResult{}, err
				}
				return devicehttp.RecoveryResult{Subject: subjectA, CheckedAt: rf.clock.Now().Add(tc.after)}, nil
			})
			w := rf.do(http.MethodPost, "/auth/token", recoveryCredsA())
			wantStatus(t, w, http.StatusConflict)
			if got := errorCode(t, w); got != devicehttp.CodeStale {
				t.Errorf("code = %q", got)
			}
			if devices, _ := rf.manager.ListDevices(t.Context(), subjectA); len(devices) != 0 {
				t.Fatalf("a stale recovery issue left %d devices", len(devices))
			}
		})
	}
}

func TestIssueMapsTheRecoveryCallbackErrors(t *testing.T) {
	t.Parallel()
	rf := newRecoveryFixture(t)

	// A refused recovery code is the one 401 of every refused issue.
	refusedPassword := rf.do(http.MethodPost, "/auth/token", map[string]string{"login": loginA, "password": "fake-wrong-password", "code": codeOK})
	wantStatus(t, refusedPassword, http.StatusUnauthorized)
	wrong := recoveryCredsA()
	wrong["recovery_code"] = "FAKE-RCVR-CODE-BAD2"
	w := rf.do(http.MethodPost, "/auth/token", wrong)
	wantStatus(t, w, http.StatusUnauthorized)
	if w.Body.String() != refusedPassword.Body.String() {
		t.Errorf("refusal bodies differ:\n%s\n%s", refusedPassword.Body.String(), w.Body.String())
	}

	cases := []struct {
		name       string
		err        error
		want       int
		code       string
		retryAfter string
	}{
		{"too many with a wait", devicehttp.TooManyAttempts(30 * time.Second), http.StatusTooManyRequests, api.CodeTooManyRequests, "30"},
		{"too many wrapped", fmt.Errorf("account: %w", devicehttp.TooManyAttempts(2*time.Minute)), http.StatusTooManyRequests, api.CodeTooManyRequests, "120"},
		{"too many without a wait", devicehttp.ErrTooManyAttempts, http.StatusTooManyRequests, api.CodeTooManyRequests, ""},
		{"too many with a negative wait", devicehttp.TooManyAttempts(-time.Second), http.StatusTooManyRequests, api.CodeTooManyRequests, ""},
		{"busy", devicehttp.ErrBusy, http.StatusServiceUnavailable, api.CodeUnavailable, "2"},
		{"failure", errors.New("the recovery table at db-internal.example.test failed"), http.StatusInternalServerError, api.CodeInternal, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rf.setFn(func(context.Context, devicehttp.Credentials) (devicehttp.RecoveryResult, error) {
				return devicehttp.RecoveryResult{}, tc.err
			})
			w := rf.do(http.MethodPost, "/auth/token", recoveryCredsA())
			wantStatus(t, w, tc.want)
			wantNoStore(t, w)
			if got := errorCode(t, w); got != tc.code {
				t.Errorf("code = %q, want %q", got, tc.code)
			}
			if got := w.Header().Get("Retry-After"); got != tc.retryAfter {
				t.Errorf("Retry-After = %q, want %q", got, tc.retryAfter)
			}
			if strings.Contains(w.Body.String(), "db-internal") {
				t.Errorf("a cause reached the client: %s", w.Body.String())
			}
		})
	}
	if devices, _ := rf.manager.ListDevices(t.Context(), subjectA); len(devices) != 0 {
		t.Fatalf("a refused recovery issue left %d devices", len(devices))
	}
}

func TestErrTooManyAttemptsAnswers429ForVerifyCredentialsToo(t *testing.T) {
	t.Parallel()
	f := newFixture(t, nil)
	f.verifyFn = func(context.Context, devicehttp.Credentials) (string, error) {
		return "", devicehttp.TooManyAttempts(10 * time.Second)
	}
	w := f.do(http.MethodPost, "/auth/token", credsA())
	wantStatus(t, w, http.StatusTooManyRequests)
	if got := w.Header().Get("Retry-After"); got != "10" {
		t.Errorf("Retry-After = %q, want 10", got)
	}
}

func TestTooManyAttemptsMatchesTheSentinel(t *testing.T) {
	t.Parallel()
	err := fmt.Errorf("wrapped: %w", devicehttp.TooManyAttempts(time.Second))
	if !errors.Is(err, devicehttp.ErrTooManyAttempts) {
		t.Fatal("TooManyAttempts does not match ErrTooManyAttempts")
	}
	if errors.Is(err, devicehttp.ErrInvalidCredentials) || errors.Is(err, devicehttp.ErrBusy) {
		t.Fatal("TooManyAttempts matches another sentinel")
	}
}

func TestNoRecoveryCodeReachesALogOrAnAnswer(t *testing.T) {
	t.Parallel()
	rf := newRecoveryFixture(t)

	wrong := recoveryCredsA()
	wrong["recovery_code"] = "FAKE-RCVR-CODE-BAD3"
	rf.do(http.MethodPost, "/auth/token", wrong)
	rf.do(http.MethodPost, "/auth/token", recoveryCredsA())
	rf.setFn(func(context.Context, devicehttp.Credentials) (devicehttp.RecoveryResult, error) {
		return devicehttp.RecoveryResult{}, errors.New("verify failed")
	})
	rf.do(http.MethodPost, "/auth/token", recoveryCredsA())

	logs := rf.logs.String()
	if logs == "" {
		t.Fatal("no log lines were written, the check below proves nothing")
	}
	for _, code := range []string{recoveryOK, "FAKE-RCVR-CODE-BAD3"} {
		if strings.Contains(logs, code) {
			t.Errorf("the log holds a recovery code")
		}
		rf.fixture.mu.Lock()
		for _, r := range rf.recorded {
			if strings.Contains(r.body, code) || strings.Contains(fmt.Sprint(r.header), code) {
				t.Errorf("an answer holds a recovery code: %d %s", r.status, r.body)
			}
		}
		rf.fixture.mu.Unlock()
	}
}
