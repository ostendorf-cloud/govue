// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account

import (
	"crypto/sha256"
	"encoding/hex"
)

// secondFactorDomain separates the second factor key from every other key
// made from an account id, [WrongPasswordKey] among them, so two uses of the
// id never collide in a shared limiter.
const secondFactorDomain = "govue/account/second-factor/v1"

// SecondFactorKey is the key of the budget of wrong second factor codes for
// the account with this id, in the [HandlerConfig.AccountLimiter]. It is the
// hex SHA-256 of a domain separator and the id, so the limiter never holds a
// raw account id.
//
// A TOTP code and a recovery code of the two step login share this one key,
// so a guess of either costs the same budget. The handlers peek the key
// before a second step and take a token only after a wrong code. A failed
// passkey second step neither peeks nor takes it.
func SecondFactorKey(id string) string {
	sum := sha256.Sum256([]byte(secondFactorDomain + "\x00" + id))

	return hex.EncodeToString(sum[:])
}
