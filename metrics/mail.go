// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package metrics

import (
	"context"
	"errors"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/ostendorf-cloud/govue/mail"
)

// The values of the result label of mail_messages_total.
const (
	// MailOK is a message the sender accepted.
	MailOK = "ok"
	// MailError is a send that failed for any reason other than a refused
	// message: the server, the network, TLS, the context.
	MailError = "error"
	// MailRefused is a message the builder refused before it reached the
	// network, see mail.ErrInvalid.
	MailRefused = "refused"
)

// countingSender counts what passes through a mail.Sender.
type countingSender struct {
	next     mail.Sender
	messages *CounterVec
}

// WrapSender returns a mail.Sender that counts every Send of next in
// mail_messages_total{result} and returns next's error unchanged. result is
// MailOK, MailError or MailRefused. A message that wraps mail.ErrInvalid is
// refused, any other error is an error. The three series start at zero, so a
// rate over them has a value before the first mail.
//
// The counter is registered into registry once, so a second WrapSender on the
// same registry panics, like any duplicate name. Wrap the one sender every
// handler shares.
func WrapSender(registry prometheus.Registerer, next mail.Sender) mail.Sender {
	messages := NewCounterVec(registry, "mail_messages_total",
		"Messages handed to the mail sender, by result.",
		Label{Name: "result", Values: []string{MailOK, MailError, MailRefused}})
	for _, result := range []string{MailOK, MailError, MailRefused} {
		messages.Add(0, result)
	}
	return &countingSender{next: next, messages: messages}
}

// Send sends m through the wrapped sender and counts the outcome.
func (s *countingSender) Send(ctx context.Context, m mail.Message) error {
	err := s.next.Send(ctx, m)
	switch {
	case err == nil:
		s.messages.Inc(MailOK)
	case errors.Is(err, mail.ErrInvalid):
		s.messages.Inc(MailRefused)
	default:
		s.messages.Inc(MailError)
	}
	return err
}
