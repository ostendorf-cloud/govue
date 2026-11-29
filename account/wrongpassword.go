// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account

import (
	"crypto/sha256"
	"encoding/hex"
)

// wrongPasswordDomain separates the wrong password key from every other key
// made from an account id, in this package or another one that shares the
// limiter, so two uses of the id never collide.
const wrongPasswordDomain = "govue/account/wrong-password/v1"

// WrongPasswordKey is the key of the budget of wrong passwords for the
// account with this id, in the [HandlerConfig.AccountLimiter] and in any other
// limiter that counts the same secret. It is the hex SHA-256 of a domain
// separator and the id, so the limiter never holds a raw account id.
//
// Every route that checks the account's password uses one key, the password
// change here and the mail change and the deletion of an account page, so
// their wrong attempts share one budget. Separate budgets would multiply the
// guesses of whoever holds a stolen session. The caller peeks the key before
// it derives, and takes a token only after a wrong password, see the
// ratelimit package.
func WrongPasswordKey(id string) string {
	sum := sha256.Sum256([]byte(wrongPasswordDomain + "\x00" + id))

	return hex.EncodeToString(sum[:])
}
