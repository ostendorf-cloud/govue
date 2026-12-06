// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
)

// failingPending wraps the memory pending store and fails a call where the
// test asks it to.
type failingPending struct {
	*account.MemoryPendingStore

	puts    atomic.Int64
	putErr  atomic.Pointer[error]
	takeErr atomic.Pointer[error]
}

func (s *failingPending) Put(ctx context.Context, key string, p account.PendingLogin) error {
	s.puts.Add(1)
	if err := s.putErr.Load(); err != nil {
		return *err
	}

	return s.MemoryPendingStore.Put(ctx, key, p)
}

func (s *failingPending) Take(ctx context.Context, key string) (account.PendingLogin, error) {
	if err := s.takeErr.Load(); err != nil {
		return account.PendingLogin{}, *err
	}

	return s.MemoryPendingStore.Take(ctx, key)
}

// staleStore is a PendingStore that misses the expiry and the attempt rules:
// Take hands out the real record, bound to the account and its hash, with
// stale changes the test sets, as a faulty adapter would.
type staleStore struct {
	*account.MemoryPendingStore

	stale func(p *account.PendingLogin)
}

func (s *staleStore) Take(ctx context.Context, key string) (account.PendingLogin, error) {
	p, err := s.MemoryPendingStore.Take(ctx, key)
	if err == nil {
		s.stale(&p)
	}

	return p, err
}

// emptySecretStore answers FindByLogin with a TOTP counter above zero and no
// secret, a state the memory store never produces.
type emptySecretStore struct {
	account.Store
}

func (s emptySecretStore) FindByLogin(ctx context.Context, login string) (account.Record, error) {
	rec, err := s.Store.FindByLogin(ctx, login)
	rec.TOTPCounter = 5
	rec.TOTPSecret = ""

	return rec, err
}

// withFailingPending gives the fixture a pending store the test can fail.
func withFailingPending(t *testing.T, f *fixture) *failingPending {
	t.Helper()

	memory, err := account.NewMemoryPendingStore(account.MemoryPendingConfig{Now: f.now})
	if err != nil {
		t.Fatalf("NewMemoryPendingStore: %v", err)
	}
	p := &failingPending{MemoryPendingStore: memory}
	f.pending = p

	return p
}

// passwordStep runs the password step for fakeLogin and fails t unless it
// leaves a pending login.
func passwordStep(t *testing.T, f *fixture) account.PasswordStep {
	t.Helper()

	step, err := f.svc.LoginPassword(t.Context(), fakeLogin, fakePassword)
	if err != nil {
		t.Fatalf("LoginPassword: %v", err)
	}
	if step.Pending == "" || step.Identity != (account.Identity{}) {
		t.Fatalf("LoginPassword = %+v, want a pending login and no identity", step)
	}

	return step
}

// wantEnded fails t unless the second step refused and ended the login.
func wantEnded(t *testing.T, step account.SecondStep, err error) {
	t.Helper()

	wantRefused(t, err)
	if step != (account.SecondStep{}) {
		t.Fatalf("second step = %+v, want the zero value: the pending login ended", step)
	}
}

// wantRetry fails t unless the second step refused and put the login back
// under a new token with the expiry of the password step.
func wantRetry(t *testing.T, step account.SecondStep, err error, old string, expires time.Time) {
	t.Helper()

	wantRefused(t, err)
	if step.Pending == "" || step.Pending == old {
		t.Fatalf("second step token = %q, want a fresh one, not empty and not %q", step.Pending, old)
	}
	if !step.ExpiresAt.Equal(expires) || step.Identity != (account.Identity{}) {
		t.Fatalf("second step = %+v, want expiry %v and no identity", step, expires)
	}
}

func TestLoginPassword_thenLoginTOTP(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	want, secret := f.confirmed(t)

	f.work.reset()
	step := passwordStep(t, f)
	if !step.TOTP || step.Passkey {
		t.Errorf("LoginPassword offers TOTP %v and passkey %v, want TOTP only", step.TOTP, step.Passkey)
	}
	if wantExp := f.now().Add(account.PendingLifetime); !step.ExpiresAt.Equal(wantExp) {
		t.Errorf("ExpiresAt = %v, want %v", step.ExpiresAt, wantExp)
	}
	wantOneDerivation(t, f)

	f.work.reset()
	code := f.code(t, secret, 0)
	got, err := f.svc.LoginTOTP(t.Context(), step.Pending, code)
	if err != nil {
		t.Fatalf("LoginTOTP: %v", err)
	}
	if got.Identity != want || got.Pending != "" || !got.ExpiresAt.IsZero() {
		t.Errorf("LoginTOTP = %+v, want identity %+v and no pending login", got, want)
	}
	if derivations, _ := f.work.snapshot(); len(derivations) != 0 {
		t.Errorf("%d Argon2id derivations in the TOTP step, want none", len(derivations))
	}
	if rec := f.record(t, fakeLogin); rec.TOTPCounter != f.now().Unix()/30 {
		t.Errorf("stored counter = %d, want %d: the code was not consumed", rec.TOTPCounter, f.now().Unix()/30)
	}

	// The token is used up.
	again, err := f.svc.LoginTOTP(t.Context(), step.Pending, code)
	wantEnded(t, again, err)

	wantNoSecretsLogged(t, f, fakePassword, secret, code, step.Pending)
}

// TestLoginPassword_everyRefusalIsTheSame is the enumeration guard of the
// password step: an unknown login and a wrong password answer the one
// unwrapped error after one derivation, and leave nothing pending.
func TestLoginPassword_everyRefusalIsTheSame(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		login    string
		password string
	}{
		{"unknown login", "bob@example.com", fakePassword},
		{"empty login", "", fakePassword},
		{"login above the length bound", strings.Repeat("a", account.MaxLoginLength+1), fakePassword},
		{"wrong password", fakeLogin, fakeWrong},
		{"empty password", fakeLogin, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var (
				asked   atomic.Int64
				pending *failingPending
			)
			f := newFixtureWith(t, func(f *fixture) {
				f.hasPasskey = func(context.Context, string) (bool, error) {
					asked.Add(1)
					return true, nil
				}
				f.allowPasswordOnly = true
				pending = withFailingPending(t, f)
			})
			f.confirmed(t)

			f.work.reset()
			step, err := f.svc.LoginPassword(t.Context(), tt.login, tt.password)
			wantRefused(t, err)
			if step != (account.PasswordStep{}) {
				t.Errorf("LoginPassword = %+v, want the zero value", step)
			}
			wantOneDerivation(t, f)

			if n := asked.Load(); n != 0 {
				t.Errorf("HasPasskey was asked %d times before a right password, want never", n)
			}
			if n := pending.puts.Load(); n != 0 {
				t.Errorf("%d pending logins were put for a refusal, want none", n)
			}
		})
	}
}

func TestLoginPassword_secondFactors(t *testing.T) {
	t.Parallel()

	errPasskey := errors.New("fake passkey lookup failure")

	tests := []struct {
		name       string
		confirm    bool
		hasPasskey func(context.Context, string) (bool, error)
		allowOnly  bool

		// emptySecret gives the account a counter above zero and no secret.
		emptySecret bool

		wantErr     error
		wantPending bool
		wantTOTP    bool
		wantPasskey bool
		wantSignIn  bool
	}{
		{name: "unconfirmed totp, no passkey", wantErr: account.ErrNoSecondFactor},
		{name: "unconfirmed totp, no passkey callback answers false", hasPasskey: answer(false, nil), wantErr: account.ErrNoSecondFactor},
		{name: "unconfirmed totp, password only allowed", allowOnly: true, wantSignIn: true},
		{name: "counter but no secret, password only allowed", emptySecret: true, allowOnly: true, wantSignIn: true},
		{name: "counter but no secret", emptySecret: true, wantErr: account.ErrNoSecondFactor},
		{name: "unconfirmed totp, passkey", hasPasskey: answer(true, nil), wantPending: true, wantPasskey: true},
		{name: "confirmed totp and passkey", confirm: true, hasPasskey: answer(true, nil), wantPending: true, wantTOTP: true, wantPasskey: true},
		{name: "confirmed totp, password only allowed", confirm: true, allowOnly: true, wantPending: true, wantTOTP: true},
		{name: "passkey lookup fails", confirm: true, hasPasskey: answer(false, errPasskey), wantErr: errPasskey},
		{name: "passkey lookup fails, password only allowed", hasPasskey: answer(false, errPasskey), allowOnly: true, wantErr: errPasskey},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var pending *failingPending
			f := newFixtureWith(t, func(f *fixture) {
				f.hasPasskey = tt.hasPasskey
				f.allowPasswordOnly = tt.allowOnly
				pending = withFailingPending(t, f)
				if tt.emptySecret {
					f.store.Store = emptySecretStore{Store: f.memory}
				}
			})

			var want account.Identity
			if tt.confirm {
				want, _ = f.confirmed(t)
			} else {
				want, _ = f.signUp(t, fakeLogin)
			}

			step, err := f.svc.LoginPassword(t.Context(), fakeLogin, fakePassword)

			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) || errors.Is(err, account.ErrInvalidCredentials) {
					t.Fatalf("LoginPassword error = %v, want %v", err, tt.wantErr)
				}
				if errors.Is(tt.wantErr, errPasskey) && errors.Is(err, account.ErrNoSecondFactor) {
					t.Fatalf("a failed passkey lookup was read as no second factor: %v", err)
				}
				if step != (account.PasswordStep{}) {
					t.Errorf("LoginPassword = %+v, want the zero value", step)
				}
				if n := pending.puts.Load(); n != 0 {
					t.Errorf("%d pending logins put, want none", n)
				}

				return
			}
			if err != nil {
				t.Fatalf("LoginPassword: %v", err)
			}

			if tt.wantSignIn {
				if step.Identity != want || step.Pending != "" || !step.ExpiresAt.IsZero() {
					t.Errorf("LoginPassword = %+v, want identity %+v and no pending login", step, want)
				}

				return
			}

			if !tt.wantPending || step.Pending == "" || step.Identity != (account.Identity{}) {
				t.Fatalf("LoginPassword = %+v, want a pending login", step)
			}
			if step.TOTP != tt.wantTOTP || step.Passkey != tt.wantPasskey {
				t.Errorf("LoginPassword offers TOTP %v and passkey %v, want %v and %v", step.TOTP, step.Passkey, tt.wantTOTP, tt.wantPasskey)
			}
		})
	}
}

func answer(has bool, err error) func(context.Context, string) (bool, error) {
	return func(context.Context, string) (bool, error) { return has, err }
}

func TestLoginPassword_hasPasskeyGetsTheAccountID(t *testing.T) {
	t.Parallel()

	var got atomic.Pointer[string]
	f := newFixtureWith(t, func(f *fixture) {
		f.hasPasskey = func(_ context.Context, id string) (bool, error) {
			got.Store(&id)
			return true, nil
		}
	})
	want, _ := f.signUp(t, fakeLogin)

	passwordStep(t, f)
	if id := got.Load(); id == nil || *id != want.ID {
		t.Errorf("HasPasskey was asked for %v, want the account id %q", id, want.ID)
	}
}

func TestLoginPassword_undecided(t *testing.T) {
	t.Parallel()

	errStore := errors.New("fake store failure")

	t.Run("hashing busy", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		f.confirmed(t)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := f.svc.LoginPassword(ctx, fakeLogin, fakePassword)
		if !errors.Is(err, account.ErrHashingBusy) || errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("LoginPassword with an ended context = %v, want account.ErrHashingBusy", err)
		}
	})

	t.Run("lookup fails", func(t *testing.T) {
		t.Parallel()

		f := newFixtureWith(t, func(f *fixture) { f.store.findErr = errStore })

		_, err := f.svc.LoginPassword(t.Context(), fakeLogin, fakePassword)
		if !errors.Is(err, errStore) || errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("LoginPassword = %v, want the store failure", err)
		}
	})

	t.Run("pending store fails", func(t *testing.T) {
		t.Parallel()

		var pending *failingPending
		f := newFixtureWith(t, func(f *fixture) { pending = withFailingPending(t, f) })
		f.confirmed(t)
		pending.putErr.Store(&errStore)

		step, err := f.svc.LoginPassword(t.Context(), fakeLogin, fakePassword)
		if !errors.Is(err, errStore) || errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("LoginPassword = %v, want the store failure", err)
		}
		if step != (account.PasswordStep{}) {
			t.Errorf("LoginPassword = %+v, want the zero value", step)
		}
	})
}

// TestLoginPassword_bindsTheRehashedHash covers an outdated hash: the
// password step rewrites it and binds the new one, so the owner's second step
// passes.
func TestLoginPassword_bindsTheRehashedHash(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	want, secret := confirmedWithOutdatedHash(t, f)

	step := passwordStep(t, f)
	if rec := f.record(t, fakeLogin); rec.PasswordHash == outdatedHash {
		t.Fatal("the password step did not rewrite the outdated hash")
	}

	got, err := f.svc.LoginTOTP(t.Context(), step.Pending, f.code(t, secret, 0))
	if err != nil || got.Identity != want {
		t.Fatalf("LoginTOTP after a rehash = %+v, %v, want %+v", got, err, want)
	}
}

// TestLoginPassword_failedRehashBindsTheOldHash covers a rehash whose write
// fails: the old hash stays, and the record binds it.
func TestLoginPassword_failedRehashBindsTheOldHash(t *testing.T) {
	t.Parallel()

	f := newFixtureWith(t, func(f *fixture) { f.store.setHashErr = errors.New("fake store failure") })
	want, secret := f.confirmed(t)
	setStoredHash(t, f, outdatedHash)

	step := passwordStep(t, f)
	got, err := f.svc.LoginTOTP(t.Context(), step.Pending, f.code(t, secret, 0))
	if err != nil || got.Identity != want {
		t.Fatalf("LoginTOTP after a failed rehash = %+v, %v, want %+v", got, err, want)
	}
}

func TestLoginTOTP_wrongCodePutsBack(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	want, secret := f.confirmed(t)
	step := passwordStep(t, f)

	wrong := f.code(t, fakeOtherSecret, 0)
	retry, err := f.svc.LoginTOTP(t.Context(), step.Pending, wrong)
	wantRetry(t, retry, err, step.Pending, step.ExpiresAt)

	// The old token is dead, also with the right code.
	old, err := f.svc.LoginTOTP(t.Context(), step.Pending, f.code(t, secret, 0))
	wantEnded(t, old, err)

	got, err := f.svc.LoginTOTP(t.Context(), retry.Pending, f.code(t, secret, 0))
	if err != nil || got.Identity != want {
		t.Fatalf("LoginTOTP with the new token = %+v, %v, want %+v", got, err, want)
	}

	wantNoSecretsLogged(t, f, fakePassword, secret, wrong, step.Pending, retry.Pending)
}

// TestLoginTOTP_everyWrongCodeCostsAnAttempt lists the codes that cost an
// attempt and put the login back.
func TestLoginTOTP_everyWrongCodeCostsAnAttempt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		code func(t *testing.T, f *fixture, secret string) string
	}{
		{"empty code", func(*testing.T, *fixture, string) string { return "" }},
		{"code with a letter", func(*testing.T, *fixture, string) string { return "12345a" }},
		{"code too long", func(*testing.T, *fixture, string) string { return "1234567" }},
		{"code of another secret", func(t *testing.T, f *fixture, _ string) string { return f.code(t, fakeOtherSecret, 0) }},
		{"code outside the window", func(t *testing.T, f *fixture, secret string) string { return f.code(t, secret, 3) }},
		{"code already used", func(t *testing.T, f *fixture, secret string) string { return f.code(t, secret, -1) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			_, secret := f.confirmed(t)
			step := passwordStep(t, f)

			retry, err := f.svc.LoginTOTP(t.Context(), step.Pending, tt.code(t, f, secret))
			wantRetry(t, retry, err, step.Pending, step.ExpiresAt)
		})
	}
}

// TestLoginTOTP_replayedCode covers a code that signed in once: in a later
// pending login it is a wrong code.
func TestLoginTOTP_replayedCode(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, secret := f.confirmed(t)
	code := f.code(t, secret, 0)

	first := passwordStep(t, f)
	if _, err := f.svc.LoginTOTP(t.Context(), first.Pending, code); err != nil {
		t.Fatalf("first LoginTOTP: %v", err)
	}

	second := passwordStep(t, f)
	retry, err := f.svc.LoginTOTP(t.Context(), second.Pending, code)
	wantRetry(t, retry, err, second.Pending, second.ExpiresAt)
}

func TestLoginTOTP_attempts(t *testing.T) {
	t.Parallel()

	t.Run("the last attempt can pass", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		want, secret := f.confirmed(t)
		token := passwordStep(t, f).Pending

		for i := 1; i < account.PendingAttempts; i++ {
			retry, err := f.svc.LoginTOTP(t.Context(), token, "000000x")
			wantRefused(t, err)
			if retry.Pending == "" {
				t.Fatalf("wrong code %d ended the login, want %d attempts", i, account.PendingAttempts)
			}
			token = retry.Pending
		}

		got, err := f.svc.LoginTOTP(t.Context(), token, f.code(t, secret, 0))
		if err != nil || got.Identity != want {
			t.Fatalf("attempt %d with the right code = %+v, %v, want %+v", account.PendingAttempts, got, err, want)
		}
	})

	t.Run("the last wrong code ends the login", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		f.confirmed(t)
		token := passwordStep(t, f).Pending

		for i := 1; i < account.PendingAttempts; i++ {
			retry, err := f.svc.LoginTOTP(t.Context(), token, "")
			wantRefused(t, err)
			token = retry.Pending
		}

		last, err := f.svc.LoginTOTP(t.Context(), token, "")
		wantEnded(t, last, err)

		again, err := f.svc.LoginTOTP(t.Context(), token, "")
		wantEnded(t, again, err)
	})
}

// TestLoginTOTP_endsTheLogin lists every refusal that ends the pending login
// instead of costing an attempt.
func TestLoginTOTP_endsTheLogin(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string

		// setup runs after the password step and returns the token to send.
		setup func(t *testing.T, f *fixture, token string) string
	}{
		{"empty token", func(*testing.T, *fixture, string) string { return "" }},
		{"malformed token", func(*testing.T, *fixture, string) string { return "not-a-token" }},
		{"token with padding", func(_ *testing.T, _ *fixture, token string) string { return token + "=" }},
		{"unknown token", func(*testing.T, *fixture, string) string {
			return strings.Repeat("A", 43)
		}},
		{"expired", func(_ *testing.T, f *fixture, token string) string {
			f.clock.Add(int64(account.PendingLifetime / time.Second))
			return token
		}},
		{"password changed meanwhile", func(t *testing.T, f *fixture, token string) string {
			setStoredHash(t, f, account.FakeHashOf(fakeNewPassword, 64*1024, 3, 4))
			return token
		}},
		{"account gone", func(t *testing.T, f *fixture, token string) string {
			if !f.memory.Disable(f.record(t, fakeLogin).ID) {
				t.Fatal("Disable found no account")
			}
			return token
		}},
		{"another account under the login", func(_ *testing.T, f *fixture, token string) string {
			other := "fake-other-account-id"
			f.store.findID.Store(&other)
			return token
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			_, secret := f.confirmed(t)
			token := tt.setup(t, f, passwordStep(t, f).Pending)

			step, err := f.svc.LoginTOTP(t.Context(), token, f.code(t, secret, 0))
			wantEnded(t, step, err)

			if events := strings.Join(f.events.all(), "\n"); strings.Contains(events, "AdvanceTOTPCounter") {
				t.Errorf("a refused second step consumed the code:\n%s", events)
			}
		})
	}
}

// TestLoginTOTP_storeMissesTheRules pins the service's own check of expiry and
// attempts after Take, for an adapter that misses them.
func TestLoginTOTP_storeMissesTheRules(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		stale func(now time.Time, p *account.PendingLogin)
	}{
		{"expired record", func(now time.Time, p *account.PendingLogin) { p.ExpiresAt = now.Add(-time.Second) }},
		{"record expiring now", func(now time.Time, p *account.PendingLogin) { p.ExpiresAt = now }},
		{"no attempts left", func(_ time.Time, p *account.PendingLogin) { p.AttemptsLeft = 0 }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixtureWith(t, func(f *fixture) {
				memory, err := account.NewMemoryPendingStore(account.MemoryPendingConfig{Now: f.now})
				if err != nil {
					t.Fatalf("NewMemoryPendingStore: %v", err)
				}
				f.pending = &staleStore{
					MemoryPendingStore: memory,
					stale:              func(p *account.PendingLogin) { tt.stale(f.now(), p) },
				}
			})
			_, secret := f.confirmed(t)
			step := passwordStep(t, f)

			got, err := f.svc.LoginTOTP(t.Context(), step.Pending, f.code(t, secret, 0))
			wantEnded(t, got, err)

			if events := strings.Join(f.events.all(), "\n"); strings.Contains(events, "AdvanceTOTPCounter") {
				t.Errorf("a refused second step consumed the code:\n%s", events)
			}
		})
	}
}

// TestLoginTOTP_justBeforeTheExpiry pins the edge: the last second of the
// lifetime still passes.
func TestLoginTOTP_justBeforeTheExpiry(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	want, secret := f.confirmed(t)
	step := passwordStep(t, f)

	f.clock.Add(int64(account.PendingLifetime/time.Second) - 1)
	got, err := f.svc.LoginTOTP(t.Context(), step.Pending, f.code(t, secret, 0))
	if err != nil || got.Identity != want {
		t.Fatalf("LoginTOTP one second before the expiry = %+v, %v, want %+v", got, err, want)
	}
}

// TestLoginTOTP_unconfirmedSecret covers a pending login of a passkey account
// whose TOTP secret was never confirmed: the code of that secret is a wrong
// code.
func TestLoginTOTP_unconfirmedSecret(t *testing.T) {
	t.Parallel()

	f := newFixtureWith(t, func(f *fixture) { f.hasPasskey = answer(true, nil) })
	_, enrolment := f.signUp(t, fakeLogin)
	step := passwordStep(t, f)

	retry, err := f.svc.LoginTOTP(t.Context(), step.Pending, f.code(t, enrolment.Secret, 0))
	wantRetry(t, retry, err, step.Pending, step.ExpiresAt)
	if rec := f.record(t, fakeLogin); rec.TOTPCounter != 0 {
		t.Errorf("stored counter = %d, want the unconfirmed 0", rec.TOTPCounter)
	}
}

func TestLoginTOTP_racingStepsSucceedOnce(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, secret := f.confirmed(t)
	step := passwordStep(t, f)
	code := f.code(t, secret, 0)

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		wins int
	)
	for range racers {
		wg.Go(func() {
			got, err := f.svc.LoginTOTP(t.Context(), step.Pending, code)
			switch {
			case err == nil:
				mu.Lock()
				wins++
				mu.Unlock()
			case err == account.ErrInvalidCredentials && got == (account.SecondStep{}): //nolint:errorlint // identity: the error must not be wrapped
			default:
				t.Errorf("racing LoginTOTP = %+v, %v, want a success or an ended login", got, err)
			}
		})
	}
	wg.Wait()

	if wins != 1 {
		t.Errorf("%d racing second steps with one token signed in, want exactly 1", wins)
	}
}

func TestLoginTOTP_undecided(t *testing.T) {
	t.Parallel()

	errStore := errors.New("fake store failure")

	t.Run("take fails", func(t *testing.T) {
		t.Parallel()

		var pending *failingPending
		f := newFixtureWith(t, func(f *fixture) { pending = withFailingPending(t, f) })
		_, secret := f.confirmed(t)
		step := passwordStep(t, f)
		pending.takeErr.Store(&errStore)

		got, err := f.svc.LoginTOTP(t.Context(), step.Pending, f.code(t, secret, 0))
		if !errors.Is(err, errStore) || errors.Is(err, account.ErrInvalidCredentials) || got != (account.SecondStep{}) {
			t.Fatalf("LoginTOTP = %+v, %v, want the store failure", got, err)
		}
	})

	t.Run("lookup fails", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		_, secret := f.confirmed(t)
		step := passwordStep(t, f)
		f.store.findErr = errStore

		got, err := f.svc.LoginTOTP(t.Context(), step.Pending, f.code(t, secret, 0))
		if !errors.Is(err, errStore) || errors.Is(err, account.ErrInvalidCredentials) || got != (account.SecondStep{}) {
			t.Fatalf("LoginTOTP = %+v, %v, want the store failure", got, err)
		}
	})

	t.Run("counter write fails", func(t *testing.T) {
		t.Parallel()

		f := newFixtureWith(t, func(f *fixture) { f.store.advanceErr = errStore })
		_, secret := f.confirmed(t)
		step := passwordStep(t, f)
		code := f.code(t, secret, 0)

		got, err := f.svc.LoginTOTP(t.Context(), step.Pending, code)
		if !errors.Is(err, errStore) || errors.Is(err, account.ErrInvalidCredentials) || got != (account.SecondStep{}) {
			t.Fatalf("LoginTOTP = %+v, %v, want the store failure", got, err)
		}

		// The pending login ended with the failure.
		again, err := f.svc.LoginTOTP(t.Context(), step.Pending, code)
		wantEnded(t, again, err)
	})

	t.Run("put back fails", func(t *testing.T) {
		t.Parallel()

		var pending *failingPending
		f := newFixtureWith(t, func(f *fixture) { pending = withFailingPending(t, f) })
		_, secret := f.confirmed(t)
		step := passwordStep(t, f)
		pending.putErr.Store(&errStore)

		got, err := f.svc.LoginTOTP(t.Context(), step.Pending, "")
		wantEnded(t, got, err)

		logs := f.logs.String()
		if !strings.Contains(logs, "level=WARN") || !strings.Contains(logs, "fake store failure") {
			t.Errorf("the failed put back was not logged as a warning with the cause:\n%s", logs)
		}
		wantNoSecretsLogged(t, f, fakePassword, secret, step.Pending)
	})
}

// TestLogin_ignoresTheTwoStepFields checks that the one shot login keeps its
// behaviour: AllowPasswordOnly does not let it skip the code.
func TestLogin_ignoresTheTwoStepFields(t *testing.T) {
	t.Parallel()

	f := newFixtureWith(t, func(f *fixture) { f.allowPasswordOnly = true })
	f.signUp(t, fakeLogin)

	_, err := f.svc.Login(t.Context(), fakeLogin, fakePassword, "")
	wantRefused(t, err)
}
