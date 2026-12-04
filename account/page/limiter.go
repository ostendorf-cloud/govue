// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"time"

	"github.com/ostendorf-cloud/govue/mail"
	"github.com/ostendorf-cloud/govue/ratelimit"
)

const (
	// accountLimiterBurst is how many wrong passwords an account may enter
	// before the page refuses it.
	accountLimiterBurst = 5

	// accountLimiterPer is the time over which one burst of tokens refills.
	accountLimiterPer = 15 * time.Minute

	// accountLimiterKeys bounds the accounts the default limiter tracks.
	accountLimiterKeys = 100_000

	// mailLimiterBurst is the global ceiling of mails of the mail change per
	// hour. The one key holds it, so the limiter tracks one key.
	mailLimiterBurst = mail.DefaultProcessSendsPerHour

	// mailboxLimiterBurst is how many mails of the mail change one mailbox
	// may get per hour.
	mailboxLimiterBurst = mail.DefaultAddressSends

	// mailLimiterPer is the time over which both mail limiters refill.
	mailLimiterPer = time.Hour

	// mailboxLimiterKeys bounds the mailboxes the default limiter tracks.
	mailboxLimiterKeys = 100_000
)

// DefaultAccountLimiter returns the limiter of the wrong password budget: a
// burst of five, refilled over fifteen minutes. [New] uses it when
// [Config.AccountLimiter] is nil. The limiter then belongs to the page alone.
//
// A site that wants the budget shared with the password change passes one
// limiter value to [Config.AccountLimiter] and to
// [account.HandlerConfig.AccountLimiter]. Both count under
// [account.WrongPasswordKey], so a wrong password on any of the routes spends
// the budget the others see. The per client limit stays in the site's chain.
func DefaultAccountLimiter() *ratelimit.Limiter {
	return ratelimit.New(accountLimiterBurst, accountLimiterPer, accountLimiterKeys)
}

// DefaultMailLimiter returns the global ceiling of the mail change: 50 mails
// per hour, under one key, [mail.CeilingKey]. [New] uses it when
// [Config.MailLimiter] is nil. The ceiling then belongs to the page alone: a
// site that wants one ceiling for every flow that sends mail passes the
// limiter of [mail.NewCeiling] instead. The ceiling is per process, so several
// replicas multiply it.
func DefaultMailLimiter() *ratelimit.Limiter {
	return ratelimit.New(mailLimiterBurst, mailLimiterPer, 1)
}

// DefaultMailboxLimiter returns the per mailbox limit of the mail change: 3
// mails per hour for one mailbox, counted under mail.MailboxKey. [New] uses
// it when [Config.MailboxLimiter] is nil.
func DefaultMailboxLimiter() *ratelimit.Limiter {
	return ratelimit.New(mailboxLimiterBurst, mailLimiterPer, mailboxLimiterKeys)
}
