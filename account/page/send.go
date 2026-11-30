// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/ostendorf-cloud/govue/logging"
	"github.com/ostendorf-cloud/govue/mail"
)

// sendTimeout bounds one mail after the answer. The context of the request is
// detached, so nothing else would end a send to a server that hangs.
const sendTimeout = 30 * time.Second

// callbackTimeout bounds a site callback that runs inside a request, such as
// [Config.Changed], whose context is detached from the client hanging up.
const callbackTimeout = 15 * time.Second

// Wait blocks until every mail and callback that a handler started after its
// answer has ended, or ctx ends. A site calls it at shutdown, after the server
// stopped taking requests, so a mail that was answered 202 still leaves.
func (h *Handlers) Wait(ctx context.Context) error {
	done := make(chan struct{})

	go func() {
		h.inflight.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("page: wait: %w", ctx.Err())
	}
}

// mailLater sends the mail that text builds for to, in a goroutine, so the
// time of the SMTP server never shows in an answer. The request context is
// detached from its cancellation and keeps its values. A failure goes to the
// log by type, and the address never does.
func (h *Handlers) mailLater(r *http.Request, what, to string, text func() mail.Message) {
	ctx := context.WithoutCancel(r.Context())

	h.inflight.Add(1)

	go func() {
		defer h.inflight.Done()

		if cause := h.deliver(ctx, to, text); cause != nil {
			h.log(ctx).ErrorContext(ctx, "page: "+what+" mail not sent", "error", cause.Error())
		}
	}()
}

// deliver builds and sends one mail. The site's text function and the Sender
// run under guard, since a panic outside the request goroutine would end the
// process. The envelope is fixed here: the text function chooses the subject
// and the body, never the sender or the recipient.
func (h *Handlers) deliver(ctx context.Context, to string, text func() mail.Message) error {
	var msg mail.Message

	if cause := guard("text function", func() { msg = text() }); cause != nil {
		return cause
	}

	msg.From = h.from
	msg.To = []string{to}

	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()

	var sendErr error

	if cause := guard("sender", func() { sendErr = h.sender.Send(ctx, msg) }); cause != nil {
		return cause
	}

	if sendErr != nil {
		return safeCause(sendErr)
	}

	return nil
}

// log returns the logger of the page with the request id of ctx, if any.
func (h *Handlers) log(ctx context.Context) *slog.Logger {
	if id := logging.RequestID(ctx); id != "" {
		return h.logger.With("request_id", id)
	}

	return h.logger
}

// guard runs fn and turns a panic into a cause that names the type of the
// panic value only, because the value can hold an address. A guarded call
// runs outside the request goroutine or under a site callback, so nothing
// would catch a re-panic: http.ErrAbortHandler is recovered like any other
// value.
func guard(what string, fn func()) (cause error) {
	defer func() {
		p := recover()
		if p == nil {
			return
		}

		cause = loggedCause(what + " panicked with " + fmt.Sprintf("%T", p))
	}()

	fn()

	return nil
}

// loggedCause is a cause whose text is safe for a log line.
type loggedCause string

func (c loggedCause) Error() string { return string(c) }

// stages are the stage names of the mail package a log line may carry.
var stages = map[string]bool{
	"dial": true, "tls": true, "greeting": true, "ehlo": true, "starttls": true,
	"auth": true, "mail": true, "rcpt": true, "data": true, "send": true,
}

// safeCause is the text of a send error that may reach a log: the stage and
// code of a *mail.Error, the text of a mail sentinel, and the Go type name of
// anything else, because a custom Sender's error can hold the address.
func safeCause(err error) (cause error) {
	defer func() {
		if recover() != nil {
			cause = loggedCause(fmt.Sprintf("send failed with %T", err))
		}
	}()

	var me *mail.Error

	switch {
	case errors.As(err, &me) && me != nil:
		stage := "unknown"
		if stages[me.Stage] {
			stage = me.Stage
		}

		return loggedCause(fmt.Sprintf("mail: smtp stage %s code %d", stage, me.Code))
	case errors.Is(err, mail.ErrInvalid):
		return loggedCause(mail.ErrInvalid.Error())
	case errors.Is(err, mail.ErrNoStartTLS):
		return loggedCause(mail.ErrNoStartTLS.Error())
	case errors.Is(err, mail.ErrNoAuth):
		return loggedCause(mail.ErrNoAuth.Error())
	case errors.Is(err, context.DeadlineExceeded):
		return loggedCause("send timed out")
	}

	return loggedCause(fmt.Sprintf("send failed with %T", err))
}

// typeCause is the text of a callback error that may reach a log: its Go type
// name only, since the error can hold a login.
func typeCause(what string, err error) error {
	return loggedCause(fmt.Sprintf("%s failed with %T", what, err))
}
