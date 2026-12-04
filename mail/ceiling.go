// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package mail

import (
	"fmt"
	"time"

	"github.com/ostendorf-cloud/govue/ratelimit"
)

// CeilingKey is the one key every flow counts a mail under at the process
// ceiling. A limiter from [NewCeiling] tracks this key only, and a second key
// would evict its bucket, so a flow that takes from a shared ceiling uses this
// key and no other.
const CeilingKey = "mail"

// ceilingPer is the time over which the process ceiling refills.
const ceilingPer = time.Hour

// NewCeiling returns the process ceiling of l: Limits.ProcessSendsPerHour mails
// per hour, in one counter. A zero field takes its default and a Limits out of
// range is refused, like [Limits.Validate].
//
// The counter belongs to the value, not to the Limits. An app that wants one
// ceiling for the contact form, the waitlist and the mail change of the
// account page calls NewCeiling once and passes the result as MailLimiter to
// each of them:
//
//	ceiling, err := mail.NewCeiling(limits)
//	...
//	contact.New(contact.Config{Limits: limits, MailLimiter: ceiling, ...})
//	optin.New(optin.Config{Limits: limits, MailLimiter: ceiling, ...})
//	page.New(page.Config{Limits: limits, MailLimiter: ceiling, ...})
//
// Every flow takes a token under [CeilingKey]. A flow built without it counts
// its own ceiling, so three flows then allow three times the limit. The
// ceiling is per process, so several replicas multiply it.
func NewCeiling(l Limits) (*ratelimit.Limiter, error) {
	if err := l.Validate(); err != nil {
		return nil, fmt.Errorf("mail: ceiling: %w", err)
	}
	l = l.WithDefaults()

	return ratelimit.New(l.ProcessSendsPerHour, ceilingPer, 1), nil
}
