// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mail

import (
	"errors"
	"fmt"
	"time"

	"github.com/ostendorf-cloud/govue/envconf"
)

// The environment variables LoadLimits reads, one per limit.
const (
	// EnvAddressSends is Limits.AddressSends.
	EnvAddressSends = "MAIL_ADDRESS_SENDS"
	// EnvProcessSendsPerHour is Limits.ProcessSendsPerHour.
	EnvProcessSendsPerHour = "MAIL_PROCESS_SENDS_PER_HOUR"
	// EnvClientRequests is Limits.ClientRequests.
	EnvClientRequests = "MAIL_CLIENT_REQUESTS"
	// EnvClientWindow is Limits.ClientWindow.
	EnvClientWindow = "MAIL_CLIENT_WINDOW"
	// EnvDialTimeout is Limits.DialTimeout.
	EnvDialTimeout = "MAIL_DIAL_TIMEOUT"
	// EnvSendTimeout is Limits.SendTimeout.
	EnvSendTimeout = "MAIL_SEND_TIMEOUT"
)

// The one default of each limit. Every package that sends mail takes its
// default from here.
const (
	// DefaultAddressSends is the mails one mailbox may get per counting
	// period.
	DefaultAddressSends = 3
	// DefaultProcessSendsPerHour is the mails one process ceiling allows per
	// hour, see [NewCeiling].
	DefaultProcessSendsPerHour = 50
	// DefaultClientRequests is the requests of one client that may start a
	// mail, per [DefaultClientWindow].
	DefaultClientRequests = 5
	// DefaultClientWindow is the time over which one client's requests
	// refill.
	DefaultClientWindow = 10 * time.Minute
	// DefaultDialTimeout bounds the TCP connect of one send.
	DefaultDialTimeout = 5 * time.Second
	// DefaultSendTimeout bounds one whole send, dial to QUIT.
	DefaultSendTimeout = 10 * time.Second
)

// The accepted ranges. A value outside is refused, so a limit cannot be set
// to zero, which would mean the default, or to a number that is no limit.
const (
	minAddressSends        = 1
	maxAddressSends        = 100
	minProcessSendsPerHour = 1
	maxProcessSendsPerHour = 100_000
	minClientRequests      = 1
	maxClientRequests      = 1_000
	minClientWindow        = time.Second
	maxClientWindow        = 24 * time.Hour
	minDialTimeout         = time.Second
	maxDialTimeout         = time.Minute
)

// Limits is the one set of mail limits and timeouts. Every package that
// sends mail takes it as Config.Limits, so an app sets a number once.
//
// A zero field means its default, so a Limits written in code is as safe as a
// loaded one. The limits are per process: with several replicas the budgets
// multiply. A Limits is a value and holds no counter. The process ceiling is
// one counter that [NewCeiling] makes from it, and the flows that take that
// one value share it. A flow built without it counts a ceiling of its own.
//
// The counting period of AddressSends is the flow's own, because a mailbox
// that must confirm an address and a mailbox that changes an account address
// run on different clocks: the waitlist counts per pending period
// (optin.Config.PendingTTL), the mail change of the account page per hour.
type Limits struct {
	// AddressSends is the mails one mailbox may get per counting period. The
	// mailbox is the one of [MailboxKey].
	AddressSends int
	// ProcessSendsPerHour is the mails one process ceiling allows per hour.
	// The flows that share the ceiling of [NewCeiling] spend one counter. A
	// flow without it has a ceiling of this size of its own.
	ProcessSendsPerHour int
	// ClientRequests is the requests of one client that may start a mail
	// per ClientWindow.
	ClientRequests int
	// ClientWindow is the time over which ClientRequests refill.
	ClientWindow time.Duration
	// DialTimeout bounds the TCP connect of one send.
	DialTimeout time.Duration
	// SendTimeout bounds one whole send, dial to QUIT.
	SendTimeout time.Duration
}

// DefaultLimits returns every limit at its default.
func DefaultLimits() Limits {
	return Limits{}.WithDefaults()
}

// WithDefaults returns l with every zero field at its default.
func (l Limits) WithDefaults() Limits {
	if l.AddressSends == 0 {
		l.AddressSends = DefaultAddressSends
	}
	if l.ProcessSendsPerHour == 0 {
		l.ProcessSendsPerHour = DefaultProcessSendsPerHour
	}
	if l.ClientRequests == 0 {
		l.ClientRequests = DefaultClientRequests
	}
	if l.ClientWindow == 0 {
		l.ClientWindow = DefaultClientWindow
	}
	if l.DialTimeout == 0 {
		l.DialTimeout = DefaultDialTimeout
	}
	if l.SendTimeout == 0 {
		l.SendTimeout = DefaultSendTimeout
	}
	return l
}

// Validate checks every limit after the defaults, and names each field that
// is out of range, never a value. A DialTimeout above the SendTimeout is
// refused, because the send deadline would end the dial first.
func (l Limits) Validate() error {
	l = l.WithDefaults()
	var problems []error
	if l.AddressSends < minAddressSends || l.AddressSends > maxAddressSends {
		problems = append(problems, fmt.Errorf("AddressSends must be between %d and %d", minAddressSends, maxAddressSends))
	}
	if l.ProcessSendsPerHour < minProcessSendsPerHour || l.ProcessSendsPerHour > maxProcessSendsPerHour {
		problems = append(problems, fmt.Errorf("ProcessSendsPerHour must be between %d and %d",
			minProcessSendsPerHour, maxProcessSendsPerHour))
	}
	if l.ClientRequests < minClientRequests || l.ClientRequests > maxClientRequests {
		problems = append(problems, fmt.Errorf("ClientRequests must be between %d and %d", minClientRequests, maxClientRequests))
	}
	if l.ClientWindow < minClientWindow || l.ClientWindow > maxClientWindow {
		problems = append(problems, fmt.Errorf("ClientWindow must be between %s and %s", minClientWindow, maxClientWindow))
	}
	if l.DialTimeout < minDialTimeout || l.DialTimeout > maxDialTimeout {
		problems = append(problems, fmt.Errorf("DialTimeout must be between %s and %s", minDialTimeout, maxDialTimeout))
	}
	if l.SendTimeout < minTimeout || l.SendTimeout > maxTimeout {
		problems = append(problems, fmt.Errorf("SendTimeout must be between %s and %s", minTimeout, maxTimeout))
	}
	if l.DialTimeout > l.SendTimeout {
		problems = append(problems, errors.New("DialTimeout must not exceed SendTimeout"))
	}
	if err := errors.Join(problems...); err != nil {
		return fmt.Errorf("mail: limits: %w", err)
	}
	return nil
}

// LoadLimits reads MAIL_ADDRESS_SENDS, MAIL_PROCESS_SENDS_PER_HOUR,
// MAIL_CLIENT_REQUESTS, MAIL_CLIENT_WINDOW, MAIL_DIAL_TIMEOUT and
// MAIL_SEND_TIMEOUT. An unset variable keeps the default. The durations take
// a Go duration such as 30s or 10m. It returns every problem in one error,
// and an error names the variable and never its value.
func LoadLimits(getenv func(string) string) (Limits, error) {
	l := envconf.New(getenv)
	limits := Limits{
		AddressSends:        l.Int(EnvAddressSends, DefaultAddressSends, minAddressSends, maxAddressSends),
		ProcessSendsPerHour: l.Int(EnvProcessSendsPerHour, DefaultProcessSendsPerHour, minProcessSendsPerHour, maxProcessSendsPerHour),
		ClientRequests:      l.Int(EnvClientRequests, DefaultClientRequests, minClientRequests, maxClientRequests),
		ClientWindow:        l.Duration(EnvClientWindow, DefaultClientWindow, minClientWindow, maxClientWindow),
		DialTimeout:         l.Duration(EnvDialTimeout, DefaultDialTimeout, minDialTimeout, maxDialTimeout),
		SendTimeout:         l.Duration(EnvSendTimeout, DefaultSendTimeout, minTimeout, maxTimeout),
	}
	// The cross check names the fields, not the variables, and only runs
	// when every value read was in range.
	err := l.Err()
	if err == nil {
		err = limits.Validate()
	}
	if err != nil {
		return Limits{}, fmt.Errorf("mail: load limits: %w", err)
	}
	return limits, nil
}

// WithLimits returns c with DialTimeout and Timeout set from l, so the
// transport follows the same numbers as the flows. A zero field of l takes
// its default. It replaces a Timeout and a DialTimeout already set.
func (c Config) WithLimits(l Limits) Config {
	l = l.WithDefaults()
	c.DialTimeout = l.DialTimeout
	c.Timeout = l.SendTimeout
	return c
}
