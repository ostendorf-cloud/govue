// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/account/accounttest"
)

// failingRecovery wraps the memory recovery store and fails a call where the
// test asks it to.
type failingRecovery struct {
	*accounttest.MemoryRecoveryStore

	replaceErr error
	useErr     error
	leftErr    error
	leftHook   func() // runs at the start of RecoveryCodesLeft
}

func (s *failingRecovery) ReplaceRecoveryCodes(ctx context.Context, id string, hashes [][sha256.Size]byte) error {
	if s.replaceErr != nil {
		return s.replaceErr
	}

	return s.MemoryRecoveryStore.ReplaceRecoveryCodes(ctx, id, hashes)
}

func (s *failingRecovery) UseRecoveryCode(ctx context.Context, id string, hash [sha256.Size]byte) error {
	if s.useErr != nil {
		return s.useErr
	}

	return s.MemoryRecoveryStore.UseRecoveryCode(ctx, id, hash)
}

func (s *failingRecovery) RecoveryCodesLeft(ctx context.Context, id string) (int, error) {
	if s.leftHook != nil {
		s.leftHook()
	}
	if s.leftErr != nil {
		return 0, s.leftErr
	}

	return s.MemoryRecoveryStore.RecoveryCodesLeft(ctx, id)
}

// recoveryUse is one call of ServiceConfig.OnRecoveryCodeUsed.
type recoveryUse struct {
	id       account.Identity
	left     int
	canceled bool
}

// recoveryFixture is a fixture with a recovery store and a recorded
// OnRecoveryCodeUsed, for a confirmed account that holds a set of codes.
type recoveryFixture struct {
	*fixture

	store *failingRecovery
	id    account.Identity
	codes []string

	mu   sync.Mutex
	uses []recoveryUse

	// then runs at the end of OnRecoveryCodeUsed when set. Set it before
	// the login that calls it.
	then func(ctx context.Context)
}

func newRecoveryFixture(t *testing.T) *recoveryFixture {
	t.Helper()

	return newRecoveryFixtureWith(t, nil)
}

// newRecoveryFixtureWith builds a recovery fixture whose fixture is
// configured by configure before the service is built.
func newRecoveryFixtureWith(t *testing.T, configure func(*fixture)) *recoveryFixture {
	t.Helper()

	r := &recoveryFixture{store: &failingRecovery{MemoryRecoveryStore: accounttest.NewMemoryRecoveryStore()}}
	r.fixture = newFixtureWith(t, func(f *fixture) {
		f.recovery = r.store
		f.onRecoveryUsed = func(ctx context.Context, id account.Identity, left int) {
			f.events.add("OnRecoveryCodeUsed " + id.ID)

			r.mu.Lock()
			r.uses = append(r.uses, recoveryUse{id: id, left: left, canceled: ctx.Err() != nil})
			r.mu.Unlock()

			if r.then != nil {
				r.then(ctx)
			}
		}
		if configure != nil {
			configure(f)
		}
	})
	r.id, _ = r.confirmed(t)

	codes, err := r.svc.ReplaceRecoveryCodes(t.Context(), r.id, fakePassword)
	if err != nil {
		t.Fatalf("ReplaceRecoveryCodes: %v", err)
	}
	r.codes = codes

	return r
}

// left is how many codes the store holds for the account.
func (r *recoveryFixture) left(t *testing.T) int {
	t.Helper()

	n, err := r.store.MemoryRecoveryStore.RecoveryCodesLeft(t.Context(), r.id.ID)
	if err != nil {
		t.Fatalf("RecoveryCodesLeft: %v", err)
	}

	return n
}

// used returns the recorded OnRecoveryCodeUsed calls.
func (r *recoveryFixture) used() []recoveryUse {
	r.mu.Lock()
	defer r.mu.Unlock()

	return append([]recoveryUse(nil), r.uses...)
}

// shownCode is the form ReplaceRecoveryCodes returns a code in.
var shownCode = regexp.MustCompile(`^[A-Z2-7]{4}-[A-Z2-7]{4}-[A-Z2-7]{4}-[A-Z2-7]{4}$`)

func TestReplaceRecoveryCodes_returnsAFreshSet(t *testing.T) {
	t.Parallel()

	r := newRecoveryFixture(t)

	if len(r.codes) != account.RecoveryCodeCount {
		t.Fatalf("ReplaceRecoveryCodes returned %d codes, want %d", len(r.codes), account.RecoveryCodeCount)
	}
	seen := map[string]bool{}
	for _, c := range r.codes {
		if !shownCode.MatchString(c) {
			t.Errorf("code %q is not four groups of four base32 characters", c)
		}
		if seen[c] {
			t.Errorf("code %q appears twice in one set", c)
		}
		seen[c] = true
	}
	if n := r.left(t); n != account.RecoveryCodeCount {
		t.Errorf("the store holds %d codes, want %d", n, account.RecoveryCodeCount)
	}

	// A new set drops every code of the old one.
	r.work.reset()
	fresh, err := r.svc.ReplaceRecoveryCodes(t.Context(), r.id, fakePassword)
	if err != nil {
		t.Fatalf("second ReplaceRecoveryCodes: %v", err)
	}
	wantOneDerivation(t, r.fixture)
	for _, c := range fresh {
		if seen[c] {
			t.Errorf("code %q of the old set is in the new one", c)
		}
	}

	step := passwordStep(t, r.fixture)
	got, err := r.svc.LoginRecovery(t.Context(), step.Pending, r.codes[0])
	wantRetry(t, got, err, step.Pending, step.ExpiresAt)

	got, err = r.svc.LoginRecovery(t.Context(), got.Pending, fresh[0])
	if err != nil || got.Identity != r.id {
		t.Fatalf("LoginRecovery with a code of the new set = %+v, %v, want identity %+v", got, err, r.id)
	}

	wantNoSecretsLogged(t, r.fixture, append(append([]string{fakePassword}, r.codes...), fresh...)...)
}

func TestReplaceRecoveryCodes_refusals(t *testing.T) {
	t.Parallel()

	t.Run("wrong password", func(t *testing.T) {
		t.Parallel()

		r := newRecoveryFixture(t)

		r.work.reset()
		codes, err := r.svc.ReplaceRecoveryCodes(t.Context(), r.id, fakeWrong)
		wantRefused(t, err)
		if codes != nil {
			t.Errorf("ReplaceRecoveryCodes returned %d codes after a wrong password, want none", len(codes))
		}
		wantOneDerivation(t, r.fixture)

		// The old set still works.
		step := passwordStep(t, r.fixture)
		if got, err := r.svc.LoginRecovery(t.Context(), step.Pending, r.codes[0]); err != nil || got.Identity != r.id {
			t.Errorf("LoginRecovery with a code of the kept set = %+v, %v", got, err)
		}
	})

	t.Run("store failure", func(t *testing.T) {
		t.Parallel()

		r := newRecoveryFixture(t)
		errStore := errors.New("fake recovery store failure")
		r.store.replaceErr = errStore

		codes, err := r.svc.ReplaceRecoveryCodes(t.Context(), r.id, fakePassword)
		if !errors.Is(err, errStore) || codes != nil {
			t.Errorf("ReplaceRecoveryCodes = %d codes, %v, want no codes and the store error", len(codes), err)
		}
	})

	t.Run("not configured", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		id, _ := f.confirmed(t)

		f.work.reset()
		codes, err := f.svc.ReplaceRecoveryCodes(t.Context(), id, fakePassword)
		if !errors.Is(err, account.ErrRecoveryNotConfigured) || codes != nil {
			t.Errorf("ReplaceRecoveryCodes = %d codes, %v, want ErrRecoveryNotConfigured", len(codes), err)
		}
		if derivations, _ := f.work.snapshot(); len(derivations) != 0 {
			t.Errorf("%d Argon2id derivations without a recovery store, want none", len(derivations))
		}
	})
}

func TestLoginRecovery_signsIn(t *testing.T) {
	t.Parallel()

	r := newRecoveryFixture(t)
	step := passwordStep(t, r.fixture)

	r.work.reset()
	before := len(r.events.all())
	got, err := r.svc.LoginRecovery(t.Context(), step.Pending, r.codes[4])
	if err != nil {
		t.Fatalf("LoginRecovery: %v", err)
	}
	if got.Identity != r.id || got.Pending != "" || !got.ExpiresAt.IsZero() {
		t.Errorf("LoginRecovery = %+v, want identity %+v and no pending login", got, r.id)
	}
	if got.RecoveryCodesLeft != account.RecoveryCodeCount-1 {
		t.Errorf("RecoveryCodesLeft = %d, want %d", got.RecoveryCodesLeft, account.RecoveryCodeCount-1)
	}
	if n := r.left(t); n != account.RecoveryCodeCount-1 {
		t.Errorf("the store holds %d codes, want %d: the code was not used up", n, account.RecoveryCodeCount-1)
	}
	if derivations, _ := r.work.snapshot(); len(derivations) != 0 {
		t.Errorf("%d Argon2id derivations in the recovery step, want none", len(derivations))
	}

	// The sessions end before the owner is told, and both before the answer.
	events := r.events.all()[before:]
	want := []string{"EndSessions " + r.id.ID, "OnRecoveryCodeUsed " + r.id.ID}
	if strings.Join(events, "|") != strings.Join(want, "|") {
		t.Errorf("events = %q, want %q", events, want)
	}
	if uses := r.used(); len(uses) != 1 || uses[0].id != r.id || uses[0].left != account.RecoveryCodeCount-1 {
		t.Errorf("OnRecoveryCodeUsed calls = %+v, want one for %+v with %d left", uses, r.id, account.RecoveryCodeCount-1)
	}

	logs := r.logs.String()
	if !strings.Contains(logs, "level=WARN msg=\"account: recovery code used\"") ||
		!strings.Contains(logs, "account_id="+r.id.ID) ||
		!strings.Contains(logs, "recovery_codes_left="+strconv.Itoa(account.RecoveryCodeCount-1)) {
		t.Errorf("the log has no Warn line with the account id and the codes left:\n%s", logs)
	}
	wantNoSecretsLogged(t, r.fixture, append([]string{fakePassword, step.Pending, strings.ReplaceAll(r.codes[4], "-", "")}, r.codes...)...)
}

func TestLoginRecovery_acceptsTypedForms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		typed func(shown string) string
	}{
		{"as shown", func(s string) string { return s }},
		{"lower case", strings.ToLower},
		{"no dashes", func(s string) string { return strings.ReplaceAll(s, "-", "") }},
		{"spaces for dashes", func(s string) string { return strings.ReplaceAll(s, "-", " ") }},
		{"surrounding spaces", func(s string) string { return "  " + s + " " }},
		{"mixed case and separators", func(s string) string { return strings.ToLower(s[:7]) + " -" + s[7:] }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := newRecoveryFixture(t)
			step := passwordStep(t, r.fixture)

			got, err := r.svc.LoginRecovery(t.Context(), step.Pending, tt.typed(r.codes[2]))
			if err != nil || got.Identity != r.id {
				t.Errorf("LoginRecovery(%q) = %+v, %v, want identity %+v", tt.typed(r.codes[2]), got, err, r.id)
			}
		})
	}
}

// TestLoginRecovery_wrongCode is the guard of a wrong code: it costs an
// attempt and puts the login back, as a wrong TOTP code does, and uses up no
// code of the account.
func TestLoginRecovery_wrongCode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		code func(r *recoveryFixture, other string) string
	}{
		{"unknown code", func(*recoveryFixture, string) string { return "AAAA-BBBB-CCCC-DDDD" }},
		{"empty", func(*recoveryFixture, string) string { return "" }},
		{"only separators", func(*recoveryFixture, string) string { return "---- ----" }},
		{"one character short", func(r *recoveryFixture, _ string) string { return r.codes[0][:len(r.codes[0])-1] }},
		{"one character long", func(r *recoveryFixture, _ string) string { return r.codes[0] + "A" }},
		{"outside the alphabet", func(r *recoveryFixture, _ string) string { return "0" + r.codes[0][1:] }},
		{"over 64 bytes of separators", func(r *recoveryFixture, _ string) string { return r.codes[0] + strings.Repeat(" ", 65-len(r.codes[0])) }},
		{"code of another account", func(_ *recoveryFixture, other string) string { return other }},
		{"TOTP code", func(*recoveryFixture, string) string { return "123456" }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := newRecoveryFixture(t)

			// Another account with codes of its own in the same store.
			bob, _ := r.signUp(t, "bob@example.com")
			others, err := r.svc.ReplaceRecoveryCodes(t.Context(), bob, fakePassword)
			if err != nil {
				t.Fatalf("ReplaceRecoveryCodes for bob: %v", err)
			}

			step := passwordStep(t, r.fixture)
			r.work.reset()
			code := tt.code(r, others[0])
			got, err := r.svc.LoginRecovery(t.Context(), step.Pending, code)
			wantRetry(t, got, err, step.Pending, step.ExpiresAt)

			if derivations, _ := r.work.snapshot(); len(derivations) != 0 {
				t.Errorf("%d Argon2id derivations for a wrong code, want none", len(derivations))
			}
			if n := r.left(t); n != account.RecoveryCodeCount {
				t.Errorf("the store holds %d codes, want %d: a wrong code used one up", n, account.RecoveryCodeCount)
			}
			if uses := r.used(); len(uses) != 0 {
				t.Errorf("OnRecoveryCodeUsed called %d times for a wrong code, want never", len(uses))
			}

			// The old token is gone, the new one still takes a right code.
			again, err := r.svc.LoginRecovery(t.Context(), step.Pending, r.codes[0])
			wantEnded(t, again, err)
			if ok, err := r.svc.LoginRecovery(t.Context(), got.Pending, r.codes[0]); err != nil || ok.Identity != r.id {
				t.Errorf("LoginRecovery on the fresh token = %+v, %v, want identity %+v", ok, err, r.id)
			}
		})
	}
}

func TestLoginRecovery_wrongCodesUseUpTheAttempts(t *testing.T) {
	t.Parallel()

	r := newRecoveryFixture(t)
	step := passwordStep(t, r.fixture)

	token := step.Pending
	for range account.PendingAttempts - 1 {
		got, err := r.svc.LoginRecovery(t.Context(), token, "AAAA-BBBB-CCCC-DDDD")
		wantRetry(t, got, err, token, step.ExpiresAt)
		token = got.Pending
	}

	got, err := r.svc.LoginRecovery(t.Context(), token, "AAAA-BBBB-CCCC-DDDD")
	wantEnded(t, got, err)
}

func TestLoginRecovery_codeIsSingleUse(t *testing.T) {
	t.Parallel()

	r := newRecoveryFixture(t)

	first := passwordStep(t, r.fixture)
	if _, err := r.svc.LoginRecovery(t.Context(), first.Pending, r.codes[1]); err != nil {
		t.Fatalf("first LoginRecovery: %v", err)
	}

	second := passwordStep(t, r.fixture)
	got, err := r.svc.LoginRecovery(t.Context(), second.Pending, r.codes[1])
	wantRetry(t, got, err, second.Pending, second.ExpiresAt)
	if n := r.left(t); n != account.RecoveryCodeCount-1 {
		t.Errorf("the store holds %d codes, want %d", n, account.RecoveryCodeCount-1)
	}
}

func TestLoginRecovery_tokenIsSingleUse(t *testing.T) {
	t.Parallel()

	r := newRecoveryFixture(t)
	step := passwordStep(t, r.fixture)

	if _, err := r.svc.LoginRecovery(t.Context(), step.Pending, r.codes[0]); err != nil {
		t.Fatalf("LoginRecovery: %v", err)
	}

	// A replay with another valid code ends at the token and uses no code.
	got, err := r.svc.LoginRecovery(t.Context(), step.Pending, r.codes[1])
	wantEnded(t, got, err)
	if n := r.left(t); n != account.RecoveryCodeCount-1 {
		t.Errorf("the store holds %d codes, want %d: the replay used a code", n, account.RecoveryCodeCount-1)
	}

	// Nor does a TOTP step on the used token pass.
	totp, err := r.svc.LoginTOTP(t.Context(), step.Pending, "123456")
	wantEnded(t, totp, err)
}

// TestLoginRecovery_concurrentUseOfOneCode races one code over several
// pending logins of the account: exactly one signs in.
func TestLoginRecovery_concurrentUseOfOneCode(t *testing.T) {
	t.Parallel()

	r := newRecoveryFixture(t)

	steps := make([]account.PasswordStep, racers)
	for i := range steps {
		steps[i] = passwordStep(t, r.fixture)
	}

	var (
		wg       sync.WaitGroup
		start    = make(chan struct{})
		signedIn atomic.Int64
		results  = make([]account.SecondStep, racers)
		errs     = make([]error, racers)
	)
	for i := range steps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i], errs[i] = r.svc.LoginRecovery(t.Context(), steps[i].Pending, r.codes[7])
			if errs[i] == nil {
				signedIn.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if n := signedIn.Load(); n != 1 {
		t.Fatalf("%d of %d racing logins with one code signed in, want exactly 1", n, racers)
	}
	for i := range steps {
		if errs[i] != nil {
			wantRetry(t, results[i], errs[i], steps[i].Pending, steps[i].ExpiresAt)
		}
	}
	if n := r.left(t); n != account.RecoveryCodeCount-1 {
		t.Errorf("the store holds %d codes, want %d", n, account.RecoveryCodeCount-1)
	}
	if uses := r.used(); len(uses) != 1 {
		t.Errorf("OnRecoveryCodeUsed called %d times, want once", len(uses))
	}
}

// TestLoginRecovery_endSessionsFails is the guard of the failure order: the
// code stays used, no identity comes back, and the owner is still told.
func TestLoginRecovery_endSessionsFails(t *testing.T) {
	t.Parallel()

	errEnd := errors.New("fake end sessions failure")

	r := newRecoveryFixture(t)
	r.endErr = errEnd
	step := passwordStep(t, r.fixture)

	got, err := r.svc.LoginRecovery(t.Context(), step.Pending, r.codes[3])
	if !errors.Is(err, errEnd) {
		t.Fatalf("LoginRecovery error = %v, want the EndSessions error wrapped", err)
	}
	if got != (account.SecondStep{}) {
		t.Errorf("LoginRecovery = %+v, want the zero value: no session may start", got)
	}
	if n := r.left(t); n != account.RecoveryCodeCount-1 {
		t.Errorf("the store holds %d codes, want %d: the code must stay used", n, account.RecoveryCodeCount-1)
	}
	if uses := r.used(); len(uses) != 1 || uses[0].left != account.RecoveryCodeCount-1 {
		t.Errorf("OnRecoveryCodeUsed calls = %+v, want one with %d left", uses, account.RecoveryCodeCount-1)
	}

	logs := r.logs.String()
	if !strings.Contains(logs, "level=WARN msg=\"account: recovery code used, but ending the sessions failed\"") ||
		!strings.Contains(logs, "account_id="+r.id.ID) {
		t.Errorf("the log has no Warn line for the failed EndSessions:\n%s", logs)
	}

	// The token is used up and the code with it.
	again, err := r.svc.LoginRecovery(t.Context(), step.Pending, r.codes[3])
	wantEnded(t, again, err)

	wantNoSecretsLogged(t, r.fixture, append([]string{fakePassword, step.Pending}, r.codes...)...)
}

func TestLoginRecovery_storeFailures(t *testing.T) {
	t.Parallel()

	errStore := errors.New("fake recovery store failure")

	t.Run("use fails", func(t *testing.T) {
		t.Parallel()

		r := newRecoveryFixture(t)
		r.store.useErr = errStore
		step := passwordStep(t, r.fixture)

		before := len(r.events.all())
		got, err := r.svc.LoginRecovery(t.Context(), step.Pending, r.codes[0])
		if !errors.Is(err, errStore) || got != (account.SecondStep{}) {
			t.Errorf("LoginRecovery = %+v, %v, want the zero value and the store error", got, err)
		}
		if events := r.events.all()[before:]; len(events) != 0 {
			t.Errorf("events after a failed use = %q, want none", events)
		}

		// The pending login ended with the failure.
		r.store.useErr = nil
		again, err := r.svc.LoginRecovery(t.Context(), step.Pending, r.codes[0])
		wantEnded(t, again, err)
	})

	// A count that fails after the code was used and the sessions ended
	// still signs in, with -1 for unknown: the owner's decision.
	t.Run("count fails", func(t *testing.T) {
		t.Parallel()

		r := newRecoveryFixture(t)
		r.store.leftErr = errStore
		step := passwordStep(t, r.fixture)

		got, err := r.svc.LoginRecovery(t.Context(), step.Pending, r.codes[0])
		if err != nil || got.Identity != r.id || got.RecoveryCodesLeft != -1 {
			t.Errorf("LoginRecovery = %+v, %v, want identity %+v with -1 codes left", got, err, r.id)
		}
		if n := r.left(t); n != account.RecoveryCodeCount-1 {
			t.Errorf("the store holds %d codes, want %d: the code must stay used", n, account.RecoveryCodeCount-1)
		}
		if uses := r.used(); len(uses) != 1 || uses[0].left != -1 {
			t.Errorf("OnRecoveryCodeUsed calls = %+v, want one with -1 left", uses)
		}
		if !strings.Contains(r.logs.String(), "level=WARN msg=\"account: recovery code used, counting the codes left failed\"") {
			t.Errorf("the log has no Warn line for the failed count:\n%s", r.logs.String())
		}
	})

	// A failed count does not turn a failed EndSessions into a sign in.
	t.Run("count and end sessions fail", func(t *testing.T) {
		t.Parallel()

		errEnd := errors.New("fake end sessions failure")

		r := newRecoveryFixture(t)
		r.store.leftErr = errStore
		r.endErr = errEnd
		step := passwordStep(t, r.fixture)

		got, err := r.svc.LoginRecovery(t.Context(), step.Pending, r.codes[0])
		if !errors.Is(err, errEnd) || got != (account.SecondStep{}) {
			t.Errorf("LoginRecovery = %+v, %v, want the zero value and the EndSessions error", got, err)
		}
	})
}

// fakePanic is the panic value of a callback. Its text must never reach the
// log, only its type.
type fakePanic struct{ text string }

func TestLoginRecovery_callbackPanics(t *testing.T) {
	t.Parallel()

	const secretText = "fake-panic-value-not-for-the-log"

	r := newRecoveryFixture(t)
	r.then = func(context.Context) { panic(fakePanic{text: secretText}) }
	step := passwordStep(t, r.fixture)

	got, err := r.svc.LoginRecovery(t.Context(), step.Pending, r.codes[0])
	if err != nil || got.Identity != r.id || got.RecoveryCodesLeft != account.RecoveryCodeCount-1 {
		t.Fatalf("LoginRecovery = %+v, %v, want identity %+v: a panic of the callback must not stop the login", got, err, r.id)
	}

	logs := r.logs.String()
	if !strings.Contains(logs, "level=WARN msg=\"account: OnRecoveryCodeUsed panicked\"") ||
		!strings.Contains(logs, "panic_type=account_test.fakePanic") {
		t.Errorf("the log has no Warn line with the panic type:\n%s", logs)
	}
	wantNoSecretsLogged(t, r.fixture, secretText)
}

func TestLoginRecovery_callbackHangs(t *testing.T) {
	t.Parallel()

	// The shortest EndSessionsTimeout NewService accepts.
	const bound = time.Second

	r := newRecoveryFixtureWith(t, func(f *fixture) { f.endTimeout = bound })

	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	returned := make(chan struct{})
	ctxErr := make(chan error, 1)
	r.then = func(ctx context.Context) {
		defer close(returned)
		<-release
		ctxErr <- ctx.Err()
	}
	// The callback goroutine ends before the test does, also on a failure.
	defer func() {
		unblock()
		<-returned
	}()

	step := passwordStep(t, r.fixture)

	type outcome struct {
		step account.SecondStep
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		got, err := r.svc.LoginRecovery(t.Context(), step.Pending, r.codes[0])
		done <- outcome{got, err}
	}()

	select {
	case o := <-done:
		if o.err != nil || o.step.Identity != r.id {
			t.Errorf("LoginRecovery = %+v, %v, want identity %+v", o.step, o.err, r.id)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("LoginRecovery waited for a hung OnRecoveryCodeUsed past its bound")
	}

	if !strings.Contains(r.logs.String(), "level=WARN msg=\"account: OnRecoveryCodeUsed did not return in time\"") {
		t.Errorf("the log has no Warn line for the hung callback:\n%s", r.logs.String())
	}

	// The callback's context ended with the bound.
	unblock()
	<-returned
	if err := <-ctxErr; !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("callback context error = %v, want context.DeadlineExceeded", err)
	}
}

func TestLoginRecovery_callbackContextOutlivesTheRequest(t *testing.T) {
	t.Parallel()

	r := newRecoveryFixture(t)
	step := passwordStep(t, r.fixture)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	// The request context ends after the code was used and the sessions
	// ended, as when the client hangs up.
	r.store.leftHook = cancel

	if _, err := r.svc.LoginRecovery(ctx, step.Pending, r.codes[0]); err != nil {
		t.Fatalf("LoginRecovery: %v", err)
	}
	if uses := r.used(); len(uses) != 1 || uses[0].canceled {
		t.Errorf("OnRecoveryCodeUsed calls = %+v, want one with a live context", uses)
	}
}

// TestLoginRecovery_notConfigured is the guard of a product without recovery
// codes: the call answers a clear error and leaves the pending login alone.
func TestLoginRecovery_notConfigured(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, secret := f.confirmed(t)
	step := passwordStep(t, f)

	got, err := f.svc.LoginRecovery(t.Context(), step.Pending, "AAAA-BBBB-CCCC-DDDD")
	if !errors.Is(err, account.ErrRecoveryNotConfigured) || got != (account.SecondStep{}) {
		t.Fatalf("LoginRecovery = %+v, %v, want ErrRecoveryNotConfigured", got, err)
	}

	// The pending login is untouched: the TOTP step on the same token passes.
	ok, err := f.svc.LoginTOTP(t.Context(), step.Pending, f.code(t, secret, 0))
	if err != nil || ok.Identity.Login != fakeLogin {
		t.Errorf("LoginTOTP after the refused recovery = %+v, %v, want a sign in", ok, err)
	}
}
