// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"time"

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
