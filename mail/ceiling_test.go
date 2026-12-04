// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mail

import (
	"testing"
	"time"
)

// ceilingTakes counts how many takes under CeilingKey a ceiling of l allows.
func ceilingTakes(t *testing.T, l Limits) int {
	t.Helper()

	c, err := NewCeiling(l)
	if err != nil {
		t.Fatalf("NewCeiling: %v", err)
	}
	n := 0
	for n < 1000 {
		if ok, _ := c.Take(CeilingKey); !ok {
			break
		}
		n++
	}
	return n
}

func TestNewCeiling(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		limits Limits
		want   int
	}{
		{"zero is the default", Limits{}, DefaultProcessSendsPerHour},
		{"set", Limits{ProcessSendsPerHour: 4}, 4},
		{"other fields do not matter", Limits{ProcessSendsPerHour: 2, AddressSends: 1}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := ceilingTakes(t, tt.limits); got != tt.want {
				t.Errorf("ceiling allows %d mails, want %d", got, tt.want)
			}
		})
	}
}

func TestNewCeiling_refusesLimitsOutOfRange(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		limits Limits
	}{
		{"negative sends", Limits{ProcessSendsPerHour: -1}},
		{"too many sends", Limits{ProcessSendsPerHour: maxProcessSendsPerHour + 1}},
		{"dial above send", Limits{DialTimeout: 30 * time.Second}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if c, err := NewCeiling(tt.limits); err == nil || c != nil {
				t.Errorf("NewCeiling = %v, %v, want a refusal", c, err)
			}
		})
	}
}

// Every call is its own counter. Sharing is the caller passing one value.
func TestNewCeiling_isOneCounterPerCall(t *testing.T) {
	t.Parallel()

	a, err := NewCeiling(Limits{ProcessSendsPerHour: 1})
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewCeiling(Limits{ProcessSendsPerHour: 1})
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := a.Take(CeilingKey); !ok {
		t.Fatal("first take of a refused")
	}
	if ok, _ := b.Take(CeilingKey); !ok {
		t.Error("a take of a spent the counter of b")
	}
}
