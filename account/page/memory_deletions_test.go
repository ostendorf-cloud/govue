// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Fake values only. None of them is anybody's account.
var delNow = time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)

func TestJobConfigValidate(t *testing.T) {
	t.Parallel()

	good := func(context.Context, string) error { return nil }

	tests := []struct {
		name string
		cfg  JobConfig
		want []string
	}{
		{"store and hook", JobConfig{Store: fakeStore{}, DeleteData: good}, nil},
		{"lease of exactly one minute", JobConfig{Store: fakeStore{}, DeleteData: good, Lease: time.Minute}, nil},
		{"no store", JobConfig{DeleteData: good}, []string{"JobConfig.Store"}},
		{"no hook", JobConfig{Store: fakeStore{}}, []string{"JobConfig.DeleteData"}},
		{"neither", JobConfig{}, []string{"JobConfig.Store", "JobConfig.DeleteData"}},
		{"negative lease", JobConfig{Store: fakeStore{}, DeleteData: good, Lease: -time.Minute}, []string{"JobConfig.Lease"}},
		{
			"lease below one minute",
			JobConfig{Store: fakeStore{}, DeleteData: good, Lease: time.Minute - time.Nanosecond},
			[]string{"JobConfig.Lease"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := strings.Join(tt.cfg.validate(), "\n")

			for _, field := range tt.want {
				if !strings.Contains(got, field) {
					t.Errorf("problems %q do not name %s", got, field)
				}
			}
			if len(tt.want) == 0 && got != "" {
				t.Errorf("problems = %q, want none", got)
			}
		})
	}
}

func TestMemoryDeletionsQueue(t *testing.T) {
	t.Parallel()

	m := NewMemoryDeletions(nil)
	due := delNow.Add(DefaultDeleteGrace)

	if m.Queued("acct-1") {
		t.Fatal("an unknown account is queued")
	}

	queued, stored, err := m.QueueDeletion(t.Context(), "acct-1", hashA, due)
	if err != nil || !queued || !stored.Equal(due) {
		t.Fatalf("QueueDeletion = %v %v %v, want true and the due time", queued, stored, err)
	}

	if !m.Queued("acct-1") {
		t.Error("the account is not queued after QueueDeletion")
	}

	// A repeat changes nothing: the first hash and the first due time stay.
	queued, stored, err = m.QueueDeletion(t.Context(), "acct-1", hashB, due.Add(time.Hour))
	if err != nil || queued || !stored.Equal(due) {
		t.Fatalf("repeat = %v %v %v, want false and the first due time", queued, stored, err)
	}

	if _, err := m.ClearDeletion(t.Context(), hashB, delNow); !errors.Is(err, ErrNotFound) {
		t.Errorf("ClearDeletion with the hash of the repeat = %v, want ErrNotFound", err)
	}

	id, err := m.ClearDeletion(t.Context(), hashA, delNow)
	if err != nil || id != "acct-1" {
		t.Fatalf("ClearDeletion = %q %v, want acct-1", id, err)
	}

	if m.Queued("acct-1") {
		t.Error("the account is still queued after ClearDeletion")
	}

	// The token is single use.
	if _, err := m.ClearDeletion(t.Context(), hashA, delNow); !errors.Is(err, ErrNotFound) {
		t.Errorf("second ClearDeletion = %v, want ErrNotFound", err)
	}
}

func TestMemoryDeletionsClearIsOnlyEarly(t *testing.T) {
	t.Parallel()

	due := delNow.Add(time.Hour)

	tests := []struct {
		name string
		at   time.Time
		want error
	}{
		{"before the due time", due.Add(-time.Nanosecond), nil},
		{"at the due time", due, ErrNotFound},
		{"after the due time", due.Add(time.Minute), ErrNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := NewMemoryDeletions(nil)
			if _, _, err := m.QueueDeletion(t.Context(), "acct-1", hashA, due); err != nil {
				t.Fatalf("QueueDeletion: %v", err)
			}

			_, err := m.ClearDeletion(t.Context(), hashA, tt.at)
			if !errors.Is(err, tt.want) {
				t.Errorf("ClearDeletion = %v, want %v", err, tt.want)
			}

			// A late revoke leaves the account queued for the job.
			if tt.want != nil && !m.Queued("acct-1") {
				t.Error("a late revoke un-queued the account")
			}
		})
	}
}

// A job whose clock runs ahead claims the account before the revoking process
// thinks it is due. The revoke must lose, or the job deletes the data of an
// account the person kept.
func TestMemoryDeletionsClearAfterClaim(t *testing.T) {
	t.Parallel()

	due := delNow.Add(time.Hour)

	tests := []struct {
		name  string
		claim time.Time
		lease time.Duration
		clear time.Time
	}{
		{"claim at the due time, revoke a minute before", due, 15 * time.Minute, due.Add(-time.Minute)},
		{"claim at the due time, revoke a nanosecond before", due, 15 * time.Minute, due.Add(-time.Nanosecond)},
		{"the lease ended, the revoke is still early", due, time.Minute, due.Add(-time.Hour)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := NewMemoryDeletions(nil)
			if _, _, err := m.QueueDeletion(t.Context(), "acct-1", hashA, due); err != nil {
				t.Fatalf("QueueDeletion: %v", err)
			}

			if ids, err := m.ClaimDeletions(t.Context(), tt.claim, 10, tt.lease); err != nil || !slices.Equal(ids, []string{"acct-1"}) {
				t.Fatalf("ClaimDeletions = %v %v, want [acct-1]", ids, err)
			}

			if _, err := m.ClearDeletion(t.Context(), hashA, tt.clear); !errors.Is(err, ErrNotFound) {
				t.Errorf("ClearDeletion of a claimed account = %v, want ErrNotFound", err)
			}

			if !m.Queued("acct-1") {
				t.Error("a refused revoke un-queued the account")
			}
		})
	}
}

func TestMemoryDeletionsClaim(t *testing.T) {
	t.Parallel()

	m := NewMemoryDeletions(nil)
	for i, id := range []string{"c", "a", "b", "later"} {
		due := delNow.Add(time.Duration(i) * time.Minute)
		if id == "later" {
			due = delNow.Add(time.Hour)
		}

		if _, _, err := m.QueueDeletion(t.Context(), id, TokenHash{byte(i + 1)}, due); err != nil {
			t.Fatalf("QueueDeletion: %v", err)
		}
	}

	at := delNow.Add(10 * time.Minute)

	got, err := m.ClaimDeletions(t.Context(), at, 2, 15*time.Minute)
	if err != nil || !slices.Equal(got, []string{"c", "a"}) {
		t.Fatalf("first claim = %v %v, want the two oldest, [c a]", got, err)
	}

	// The claimed ones stay hidden until the lease ends, the rest follow.
	got, _ = m.ClaimDeletions(t.Context(), at, 10, 15*time.Minute)
	if !slices.Equal(got, []string{"b"}) {
		t.Errorf("second claim = %v, want [b]", got)
	}

	if got, _ = m.ClaimDeletions(t.Context(), at.Add(14*time.Minute), 10, time.Minute); len(got) != 0 {
		t.Errorf("claim before the lease ended = %v, want none", got)
	}

	got, _ = m.ClaimDeletions(t.Context(), at.Add(15*time.Minute), 10, time.Minute)
	if !slices.Equal(got, []string{"c", "a", "b"}) {
		t.Errorf("claim after the lease ended = %v, want [c a b]", got)
	}

	if got, _ = m.ClaimDeletions(t.Context(), at, 0, time.Minute); len(got) != 0 {
		t.Errorf("claim with limit 0 = %v, want none", got)
	}
}

func TestMemoryDeletionsDeleteAccount(t *testing.T) {
	t.Parallel()

	due := delNow.Add(time.Hour)

	var (
		mu      sync.Mutex
		removed []string
	)

	failWith := error(nil)
	m := NewMemoryDeletions(func(_ context.Context, id string) error {
		mu.Lock()
		defer mu.Unlock()

		if failWith != nil {
			return failWith
		}

		removed = append(removed, id)

		return nil
	})

	if _, _, err := m.QueueDeletion(t.Context(), "acct-1", hashA, due); err != nil {
		t.Fatalf("QueueDeletion: %v", err)
	}

	if err := m.DeleteAccount(t.Context(), "acct-1", due.Add(-time.Nanosecond)); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteAccount before the due time = %v, want ErrNotFound", err)
	}
	if err := m.DeleteAccount(t.Context(), "acct-2", due); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteAccount of an account that is not queued = %v, want ErrNotFound", err)
	}

	failWith = errFake
	if err := m.DeleteAccount(t.Context(), "acct-1", due); !errors.Is(err, errFake) {
		t.Errorf("DeleteAccount with a failing remove = %v, want the failure", err)
	}
	if !m.Queued("acct-1") {
		t.Error("a failed removal un-queued the account")
	}

	failWith = nil
	if err := m.DeleteAccount(t.Context(), "acct-1", due); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}
	if !slices.Equal(removed, []string{"acct-1"}) || m.Queued("acct-1") {
		t.Errorf("removed = %v, queued = %v, want the account removed once and forgotten", removed, m.Queued("acct-1"))
	}

	// It acts once.
	if err := m.DeleteAccount(t.Context(), "acct-1", due); !errors.Is(err, ErrNotFound) {
		t.Errorf("second DeleteAccount = %v, want ErrNotFound", err)
	}
}

func TestMemoryDeletionsHonoursAnEndedContext(t *testing.T) {
	t.Parallel()

	m := NewMemoryDeletions(nil)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, _, err := m.QueueDeletion(ctx, "acct-1", hashA, delNow); !errors.Is(err, context.Canceled) {
		t.Errorf("QueueDeletion = %v, want context.Canceled", err)
	}
	if m.Queued("acct-1") {
		t.Error("a cancelled QueueDeletion queued the account")
	}
}
