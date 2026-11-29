// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/govue/account"
)

// wantOneDerivation fails t unless exactly one Argon2id derivation ran at
// today's parameters and no TOTP HMAC. It is the work of a password check
// without a code.
func wantOneDerivation(t *testing.T, f *fixture) {
	t.Helper()

	derivations, macs := f.work.snapshot()
	if len(derivations) != 1 {
		t.Fatalf("%d Argon2id derivations ran, want exactly 1", len(derivations))
	}
	d := derivations[0]
	if d.memoryKiB != 64*1024 || d.time != 3 || d.threads != 4 || d.keyLen != 32 {
		t.Errorf("derivation at m=%d,t=%d,p=%d,len=%d, want today's m=65536,t=3,p=4,len=32", d.memoryKiB, d.time, d.threads, d.keyLen)
	}
	if len(macs) != 0 {
		t.Errorf("%d TOTP HMACs ran, want none", len(macs))
	}
}

func TestService_VerifyPassword(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string

		// setup prepares the store and returns the identity and password
		// of the attempt.
		setup   func(t *testing.T, f *fixture) (account.Identity, string)
		wantErr bool
	}{
		{"right password", func(t *testing.T, f *fixture) (account.Identity, string) {
			id, _ := f.confirmed(t)
			return id, fakePassword
		}, false},
		{"wrong password", func(t *testing.T, f *fixture) (account.Identity, string) {
			id, _ := f.confirmed(t)
			return id, fakeWrong
		}, true},
		{"unknown login", func(t *testing.T, f *fixture) (account.Identity, string) {
			id, _ := f.confirmed(t)
			id.Login = "bob@example.com"
			return id, fakePassword
		}, true},
		{"empty login", func(t *testing.T, f *fixture) (account.Identity, string) {
			id, _ := f.confirmed(t)
			id.Login = ""
			return id, fakePassword
		}, true},
		{"login above the length bound", func(t *testing.T, f *fixture) (account.Identity, string) {
			id, _ := f.confirmed(t)
			id.Login = strings.Repeat("a", account.MaxLoginLength+1)
			return id, fakePassword
		}, true},
		{"id of another account", func(t *testing.T, f *fixture) (account.Identity, string) {
			id, _ := f.confirmed(t)
			id.ID = "memory-999"
			return id, fakePassword
		}, true},
		{"password above the length bound", func(t *testing.T, f *fixture) (account.Identity, string) {
			id, _ := f.confirmed(t)
			return id, strings.Repeat("x", account.MaxPasswordLength+1)
		}, true},
		{"account without a password", func(t *testing.T, f *fixture) (account.Identity, string) {
			id, _ := f.confirmed(t)
			setStoredHash(t, f, "")
			return id, fakePassword
		}, true},
		{"corrupted password hash", func(t *testing.T, f *fixture) (account.Identity, string) {
			id, _ := f.confirmed(t)
			setStoredHash(t, f, "fake-not-a-hash")
			return id, fakePassword
		}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			id, password := tt.setup(t, f)
			hash := f.record(t, fakeLogin).PasswordHash
			before := len(f.events.all())

			f.work.reset()

			err := f.svc.VerifyPassword(t.Context(), id, password)
			if tt.wantErr {
				wantRefused(t, err)
			} else if err != nil {
				t.Fatalf("VerifyPassword = %v, want nil", err)
			}

			// A right password costs the same as every refusal.
			wantOneDerivation(t, f)
			wantNoSecretsLogged(t, f, fakePassword, password)

			if after := f.events.all(); len(after) != before {
				t.Errorf("a password check wrote to the store: %v", after[before:])
			}
			if got := f.record(t, fakeLogin).PasswordHash; got != hash {
				t.Error("a password check changed the stored hash")
			}
		})
	}
}

func TestService_VerifyPassword_undecided(t *testing.T) {
	t.Parallel()

	t.Run("hashing busy", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		id, _ := f.confirmed(t)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		err := f.svc.VerifyPassword(ctx, id, fakePassword)
		if !errors.Is(err, account.ErrHashingBusy) || errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("VerifyPassword with an ended context = %v, want account.ErrHashingBusy alone", err)
		}
	})

	t.Run("store failure", func(t *testing.T) {
		t.Parallel()

		errStore := errors.New("fake store failure")
		f := newFixture(t)
		id, _ := f.confirmed(t)
		f.store.findErr = errStore
		f.work.reset()

		err := f.svc.VerifyPassword(t.Context(), id, fakePassword)
		if !errors.Is(err, errStore) || errors.Is(err, account.ErrInvalidCredentials) {
			t.Fatalf("VerifyPassword = %v, want the store failure alone", err)
		}
		if derivations, _ := f.work.snapshot(); len(derivations) != 0 {
			t.Errorf("%d derivations ran for an undecided check, want 0", len(derivations))
		}
	})
}

func TestService_HasPassword(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		setup func(t *testing.T, f *fixture) account.Identity
		want  bool
	}{
		{"account with a password", func(t *testing.T, f *fixture) account.Identity {
			id, _ := f.confirmed(t)
			return id
		}, true},
		{"account with an empty hash", func(t *testing.T, f *fixture) account.Identity {
			id, _ := f.confirmed(t)
			setStoredHash(t, f, "")
			return id
		}, false},
		{"unknown login", func(t *testing.T, f *fixture) account.Identity {
			id, _ := f.confirmed(t)
			id.Login = "bob@example.com"
			return id
		}, false},
		{"id of another account", func(t *testing.T, f *fixture) account.Identity {
			id, _ := f.confirmed(t)
			id.ID = "memory-999"
			return id
		}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			id := tt.setup(t, f)
			f.work.reset()

			got, err := f.svc.HasPassword(t.Context(), id)
			if err != nil {
				t.Fatalf("HasPassword: %v", err)
			}
			if got != tt.want {
				t.Errorf("HasPassword = %v, want %v", got, tt.want)
			}
			if derivations, _ := f.work.snapshot(); len(derivations) != 0 {
				t.Errorf("%d derivations ran, want none: nothing is verified", len(derivations))
			}
		})
	}

	t.Run("store failure", func(t *testing.T) {
		t.Parallel()

		errStore := errors.New("fake store failure")
		f := newFixture(t)
		id, _ := f.confirmed(t)
		f.store.findErr = errStore

		got, err := f.svc.HasPassword(t.Context(), id)
		if !errors.Is(err, errStore) || got {
			t.Fatalf("HasPassword = %v, %v, want false and the store failure", got, err)
		}
	})
}

func TestService_EndSessions(t *testing.T) {
	t.Parallel()

	t.Run("runs the callback with the id", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)
		before := len(f.events.all())

		if err := f.svc.EndSessions(t.Context(), "fake-account-id"); err != nil {
			t.Fatalf("EndSessions: %v", err)
		}

		got := f.events.all()[before:]
		if len(got) != 1 || got[0] != "EndSessions fake-account-id" {
			t.Fatalf("events = %v, want one EndSessions for the id", got)
		}
	})

	t.Run("returns the callback error as it is", func(t *testing.T) {
		t.Parallel()

		errEnd := errors.New("fake session store failure")
		f := newFixtureWith(t, func(f *fixture) { f.endErr = errEnd })

		err := f.svc.EndSessions(t.Context(), "fake-account-id")
		if err != errEnd { //nolint:errorlint // identity, not errors.Is: the error must come back as it is
			t.Fatalf("EndSessions = %v, want the callback error unchanged", err)
		}
		if errors.Is(err, account.ErrSessionsNotEnded) {
			t.Error("EndSessions answered ErrSessionsNotEnded, which belongs to a password change")
		}
	})

	t.Run("outlives a cancelled request", func(t *testing.T) {
		t.Parallel()

		f := newFixture(t)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		if err := f.svc.EndSessions(ctx, "fake-account-id"); err != nil {
			t.Fatalf("EndSessions: %v", err)
		}
		if err := <-f.endCtxErrs; err != nil {
			t.Errorf("the callback ran with an ended context: %v", err)
		}
	})

	t.Run("has a deadline", func(t *testing.T) {
		t.Parallel()

		f := newFixtureWith(t, func(f *fixture) {
			f.endBlocks = true
			f.endTimeout = account.MinEndSessionsTimeout
		})

		done := make(chan error, 1)
		go func() { done <- f.svc.EndSessions(t.Context(), "fake-account-id") }()

		select {
		case err := <-done:
			if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, account.ErrSessionsNotEnded) {
				t.Fatalf("EndSessions = %v, want the deadline alone", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("EndSessions still waits for a hung callback after 5 s")
		}
	})
}
