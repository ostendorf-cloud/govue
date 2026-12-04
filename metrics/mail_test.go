// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/ostendorf-cloud/govue/mail"
)

// fakeSender answers every Send with err and records the messages it got.
type fakeSender struct {
	err  error
	sent []mail.Message
}

func (f *fakeSender) Send(_ context.Context, m mail.Message) error {
	f.sent = append(f.sent, m)
	return f.err
}

func TestWrapSender_CountsByResult(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		err     error
		wantOK  string
		wantErr string
		wantRef string
	}{
		{name: "accepted", err: nil, wantOK: "1", wantErr: "0", wantRef: "0"},
		{name: "refused by the builder", err: fmt.Errorf("send: %w", mail.ErrInvalid), wantOK: "0", wantErr: "0", wantRef: "1"},
		{name: "server reply", err: &mail.Error{Stage: "rcpt", Code: 550}, wantOK: "0", wantErr: "1", wantRef: "0"},
		{name: "no STARTTLS", err: mail.ErrNoStartTLS, wantOK: "0", wantErr: "1", wantRef: "0"},
		{name: "context deadline", err: context.DeadlineExceeded, wantOK: "0", wantErr: "1", wantRef: "0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			registry := prometheus.NewRegistry()
			next := &fakeSender{err: tc.err}
			sender := WrapSender(registry, next)

			err := sender.Send(t.Context(), mail.Message{Subject: "hello"})
			if err != tc.err { //nolint:errorlint // identity is the assertion: errors.Is would pass a wrapped error too
				t.Fatalf("err = %v, want the error of the wrapped sender", err)
			}
			if len(next.sent) != 1 || next.sent[0].Subject != "hello" {
				t.Fatalf("wrapped sender got %+v, want the message once", next.sent)
			}

			want := fmt.Sprintf(`
# HELP mail_messages_total Messages handed to the mail sender, by result.
# TYPE mail_messages_total counter
mail_messages_total{result="error"} %s
mail_messages_total{result="ok"} %s
mail_messages_total{result="refused"} %s
`, tc.wantErr, tc.wantOK, tc.wantRef)
			if err := testutil.GatherAndCompare(registry, strings.NewReader(want), "mail_messages_total"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWrapSender_AddsUpAcrossSends(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	next := &fakeSender{}
	sender := WrapSender(registry, next)

	for _, err := range []error{nil, nil, mail.ErrInvalid, errors.New("boom"), nil} {
		next.err = err
		_ = sender.Send(t.Context(), mail.Message{}) // the result is counted, the error is asserted above
	}

	want := `
# HELP mail_messages_total Messages handed to the mail sender, by result.
# TYPE mail_messages_total counter
mail_messages_total{result="error"} 1
mail_messages_total{result="ok"} 3
mail_messages_total{result="refused"} 1
`
	if err := testutil.GatherAndCompare(registry, strings.NewReader(want), "mail_messages_total"); err != nil {
		t.Fatal(err)
	}
}

func TestWrapSender_SecondWrapOnOneRegistryPanics(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	WrapSender(registry, &fakeSender{})

	if err := panicError(t, func() { WrapSender(registry, &fakeSender{}) }); err == nil {
		t.Fatal("a second WrapSender on the same registry did not panic")
	}
}
