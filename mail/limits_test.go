// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mail

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestDefaultLimits(t *testing.T) {
	t.Parallel()

	want := Limits{
		AddressSends:        3,
		ProcessSendsPerHour: 50,
		ClientRequests:      5,
		ClientWindow:        10 * time.Minute,
		DialTimeout:         5 * time.Second,
		SendTimeout:         10 * time.Second,
	}
	if got := DefaultLimits(); got != want {
		t.Errorf("DefaultLimits() = %+v, want %+v", got, want)
	}
	if err := DefaultLimits().Validate(); err != nil {
		t.Errorf("the defaults are invalid: %v", err)
	}
	// A zero Limits is the defaults, so a literal in code is as safe as a
	// loaded one.
	if err := (Limits{}).Validate(); err != nil {
		t.Errorf("zero Limits is invalid: %v", err)
	}
	if got := (Limits{}).WithDefaults(); got != want {
		t.Errorf("zero WithDefaults() = %+v, want %+v", got, want)
	}
}

func TestLimits_WithDefaultsKeepsSetFields(t *testing.T) {
	t.Parallel()

	got := Limits{AddressSends: 7, SendTimeout: 20 * time.Second}.WithDefaults()
	if got.AddressSends != 7 || got.SendTimeout != 20*time.Second {
		t.Errorf("set fields changed: %+v", got)
	}
	if got.ProcessSendsPerHour != DefaultProcessSendsPerHour || got.DialTimeout != DefaultDialTimeout {
		t.Errorf("zero fields did not take the default: %+v", got)
	}
}

func TestLoadLimits(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		values map[string]string
		want   Limits
	}{
		{name: "nothing set", values: map[string]string{}, want: DefaultLimits()},
		{
			name:   "one override",
			values: map[string]string{"MAIL_ADDRESS_SENDS": "5"},
			want: func() Limits {
				l := DefaultLimits()
				l.AddressSends = 5
				return l
			}(),
		},
		{
			name: "every override",
			values: map[string]string{
				"MAIL_ADDRESS_SENDS":          "2",
				"MAIL_PROCESS_SENDS_PER_HOUR": "200",
				"MAIL_CLIENT_REQUESTS":        "9",
				"MAIL_CLIENT_WINDOW":          "1h",
				"MAIL_DIAL_TIMEOUT":           "3s",
				"MAIL_SEND_TIMEOUT":           "45s",
			},
			want: Limits{
				AddressSends:        2,
				ProcessSendsPerHour: 200,
				ClientRequests:      9,
				ClientWindow:        time.Hour,
				DialTimeout:         3 * time.Second,
				SendTimeout:         45 * time.Second,
			},
		},
		{
			name:   "a day count",
			values: map[string]string{"MAIL_CLIENT_WINDOW": "1d"},
			want: func() Limits {
				l := DefaultLimits()
				l.ClientWindow = 24 * time.Hour
				return l
			}(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := LoadLimits(env(tt.values))
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("LoadLimits() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestLoadLimits_refuses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		values map[string]string
		// names are the variables or fields the error must name.
		names []string
	}{
		{"zero sends", map[string]string{"MAIL_ADDRESS_SENDS": "0"}, []string{"MAIL_ADDRESS_SENDS"}},
		{"too many sends", map[string]string{"MAIL_ADDRESS_SENDS": "101"}, []string{"MAIL_ADDRESS_SENDS"}},
		{"not a number", map[string]string{"MAIL_PROCESS_SENDS_PER_HOUR": "many"}, []string{"MAIL_PROCESS_SENDS_PER_HOUR"}},
		{"negative requests", map[string]string{"MAIL_CLIENT_REQUESTS": "-1"}, []string{"MAIL_CLIENT_REQUESTS"}},
		{"short window", map[string]string{"MAIL_CLIENT_WINDOW": "10ms"}, []string{"MAIL_CLIENT_WINDOW"}},
		{"long window", map[string]string{"MAIL_CLIENT_WINDOW": "48h"}, []string{"MAIL_CLIENT_WINDOW"}},
		{"not a duration", map[string]string{"MAIL_DIAL_TIMEOUT": "soon"}, []string{"MAIL_DIAL_TIMEOUT"}},
		{"send timeout too long", map[string]string{"MAIL_SEND_TIMEOUT": "1h"}, []string{"MAIL_SEND_TIMEOUT"}},
		{
			"dial above send",
			map[string]string{"MAIL_DIAL_TIMEOUT": "30s", "MAIL_SEND_TIMEOUT": "10s"},
			[]string{"DialTimeout", "SendTimeout"},
		},
		{
			"every problem at once",
			map[string]string{"MAIL_ADDRESS_SENDS": "0", "MAIL_CLIENT_REQUESTS": "0", "MAIL_SEND_TIMEOUT": "x"},
			[]string{"MAIL_ADDRESS_SENDS", "MAIL_CLIENT_REQUESTS", "MAIL_SEND_TIMEOUT"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := LoadLimits(env(tt.values))
			if err == nil {
				t.Fatalf("LoadLimits() = %+v, want an error", got)
			}
			if got != (Limits{}) {
				t.Errorf("LoadLimits() returned %+v with an error, want the zero value", got)
			}
			for _, name := range tt.names {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("error %q does not name %s", err, name)
				}
			}
			// A refused value is never shown.
			for _, value := range tt.values {
				if len(value) > 3 && strings.Contains(err.Error(), value) {
					t.Errorf("error %q shows the value %q", err, value)
				}
			}
		})
	}
}

func TestLimits_Validate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		limits  Limits
		wantErr bool
	}{
		{"defaults", Limits{}, false},
		{"upper bounds", Limits{
			AddressSends: 100, ProcessSendsPerHour: 100_000, ClientRequests: 1000,
			ClientWindow: 24 * time.Hour, DialTimeout: time.Minute, SendTimeout: 5 * time.Minute,
		}, false},
		{"dial equals send", Limits{DialTimeout: 10 * time.Second, SendTimeout: 10 * time.Second}, false},
		{"negative sends", Limits{AddressSends: -1}, true},
		{"too many sends per address", Limits{AddressSends: 101}, true},
		{"too many sends per hour", Limits{ProcessSendsPerHour: 100_001}, true},
		{"negative window", Limits{ClientWindow: -time.Second}, true},
		{"sub second window", Limits{ClientWindow: time.Millisecond}, true},
		{"sub second dial", Limits{DialTimeout: time.Millisecond}, true},
		{"negative send timeout", Limits{SendTimeout: -time.Second}, true},
		{"send timeout above the ceiling", Limits{SendTimeout: 6 * time.Minute}, true},
		{"dial above send", Limits{DialTimeout: 20 * time.Second, SendTimeout: 10 * time.Second}, true},
		// A dial that is fine against the default send timeout, but not
		// against a lowered one: the defaults fill in first.
		{"dial above the default send", Limits{DialTimeout: 11 * time.Second}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.limits.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestConfig_WithLimits(t *testing.T) {
	t.Parallel()

	base := Config{Host: testHost, Timeout: 2 * time.Minute}
	got := base.WithLimits(Limits{DialTimeout: 2 * time.Second, SendTimeout: 8 * time.Second})
	if got.DialTimeout != 2*time.Second || got.Timeout != 8*time.Second {
		t.Errorf("WithLimits set DialTimeout %v and Timeout %v", got.DialTimeout, got.Timeout)
	}
	if base.Timeout != 2*time.Minute || base.DialTimeout != 0 {
		t.Errorf("WithLimits changed its receiver: %+v", base)
	}
	if got.Host != testHost {
		t.Errorf("WithLimits dropped Host")
	}

	defaults := base.WithLimits(Limits{})
	if defaults.DialTimeout != DefaultDialTimeout || defaults.Timeout != DefaultSendTimeout {
		t.Errorf("zero Limits gave DialTimeout %v and Timeout %v", defaults.DialTimeout, defaults.Timeout)
	}
	if err := got.Validate(); err != nil {
		t.Errorf("a Config with limits is invalid: %v", err)
	}
}

func TestConfig_DialTimeoutRange(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name    string
		timeout time.Duration
		wantErr bool
	}{
		{"unset", 0, false},
		{"one second", time.Second, false},
		{"negative", -time.Second, true},
		{"above the ceiling", 6 * time.Minute, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := Config{Host: testHost, DialTimeout: tt.timeout}.Validate()
			if (err != nil) != tt.wantErr {
				t.Errorf("Validate() = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// DialTimeout ends the dial long before Timeout, with the dial stage and
// DeadlineExceeded in the chain.
func TestSMTP_DialTimeout(t *testing.T) {
	t.Parallel()

	cfg := Config{
		Host: testHost, Timeout: time.Minute, DialTimeout: 100 * time.Millisecond,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(10 * time.Second):
				return nil, errors.New("dial was not bounded")
			}
		},
	}
	start := time.Now()
	err := newSender(t, cfg).Send(context.Background(), validMessage())
	var se *Error
	if !errors.As(err, &se) || se.Stage != "dial" || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want a dial error with DeadlineExceeded", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("took %v, want about 100ms", time.Since(start))
	}
}

// A dialer that gives up with an error of its own once the dial deadline
// passes still leaves DeadlineExceeded in the chain, so the cause of the stop
// is named. TestSMTP_DialTimeout uses a dialer that returns ctx.Err() itself.
func TestSMTP_DialTimeoutNamesTheDeadlineForAPlainDialError(t *testing.T) {
	t.Parallel()

	errDialer := errors.New("dialer gave up")
	cfg := Config{
		Host: testHost, Timeout: time.Minute, DialTimeout: 100 * time.Millisecond,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			<-ctx.Done()
			return nil, errDialer
		},
	}
	err := newSender(t, cfg).Send(context.Background(), validMessage())
	var se *Error
	if !errors.As(err, &se) || se.Stage != "dial" {
		t.Fatalf("err = %v, want a dial error", err)
	}
	if !errors.Is(err, errDialer) {
		t.Errorf("err = %v, lost the error of the dialer", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want DeadlineExceeded in the chain", err)
	}
}

// A dial error with no deadline behind it does not claim one.
func TestSMTP_DialErrorWithoutDeadlineHasNoDeadline(t *testing.T) {
	t.Parallel()

	errDialer := errors.New("connection refused")
	cfg := Config{
		Host: testHost, Timeout: time.Minute, DialTimeout: time.Minute,
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, errDialer
		},
	}
	err := newSender(t, cfg).Send(context.Background(), validMessage())
	if !errors.Is(err, errDialer) || errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the dialer error and no DeadlineExceeded", err)
	}
}

// A send with a DialTimeout still completes the whole conversation after the
// dial returns.
func TestSMTP_DialTimeoutSendsTheMessage(t *testing.T) {
	t.Parallel()

	f := newFake(t)
	cfg := credentials(f.config())
	cfg.DialTimeout = time.Second
	if err := newSender(t, cfg).Send(t.Context(), validMessage()); err != nil {
		t.Fatal(err)
	}
	if f.dataCount != 1 {
		t.Fatalf("dataCount = %d, want 1", f.dataCount)
	}
}

// The deadline of the whole send still wins over a longer DialTimeout, and the
// error then names the send, not only the dial.
func TestSMTP_SendDeadlineBeatsDialTimeout(t *testing.T) {
	t.Parallel()

	cfg := Config{
		Host: testHost, Timeout: time.Second, DialTimeout: time.Minute,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	start := time.Now()
	err := newSender(t, cfg).Send(context.Background(), validMessage())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("took %v, want about 1s", time.Since(start))
	}
}
