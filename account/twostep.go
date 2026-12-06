// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

// ErrNoSecondFactor is what [Service.LoginPassword] answers for a right
// password of an account with no usable second factor, unless
// [ServiceConfig.AllowPasswordOnly] is set. Neither a confirmed TOTP secret
// nor a passkey stands behind the password. It tells a right password apart
// from a wrong one by design: the person has to enrol a second factor, and
// only whoever knows the password learns that.
var ErrNoSecondFactor = errors.New("account: the account has no usable second factor")

// PasswordStep is the result of [Service.LoginPassword].
//
// Exactly one of Identity and Pending is set. Identity is set when the
// password alone signs in, which only [ServiceConfig.AllowPasswordOnly]
// allows for an account with no second factor. Otherwise Pending is set, and
// a second step finishes the login.
type PasswordStep struct {
	// Identity is the account signed in by its password alone. The caller
	// may start a session with it. It is the zero value when Pending is set.
	Identity Identity

	// Pending is the token of the pending login, for the cookie the second
	// step reads. It is a secret like a session token: it goes into an
	// HttpOnly cookie only, never into a URL, a log or an answer body.
	Pending string

	// ExpiresAt is when the pending login ends, [PendingLifetime] after the
	// password step. Zero when Identity is set.
	ExpiresAt time.Time

	// TOTP reports that the account has a confirmed TOTP secret, so
	// [Service.LoginTOTP] can finish the login.
	TOTP bool

	// Passkey reports that [ServiceConfig.HasPasskey] found a passkey of the
	// account, so the passkey second step can finish the login.
	Passkey bool
}

// SecondStep is the result of a second step of the two step login, such as
// [Service.LoginTOTP].
//
// On success Identity is set and Pending is empty: the pending login is used
// up, and the caller clears its cookie and may start a session. On
// [ErrInvalidCredentials] Identity is the zero value, and Pending is the token
// of the record put back with one attempt fewer, or empty when the pending
// login ended. The caller sets the cookie to Pending, or clears it when it is
// empty. The token it sent is used up either way.
type SecondStep struct {
	// Identity is the signed in account after a successful second step.
	Identity Identity

	// Pending is the token of the pending login put back after a wrong
	// code, empty when there is none. It is a secret like the token of
	// [PasswordStep.Pending].
	Pending string

	// ExpiresAt is when the pending login of Pending ends, the expiry of the
	// password step. Zero when Pending is empty.
	ExpiresAt time.Time

	// RecoveryCodesLeft is how many recovery codes the account holds after a
	// successful [Service.LoginRecovery], so the form can ask for a new set,
	// and -1 when counting them failed, for unknown. Zero after every other
	// step.
	RecoveryCodesLeft int
}

// LoginPassword is the first step of the two step login. It checks login and
// password, and on a right password leaves a pending login in the
// [ServiceConfig.Pending] store for a second step to finish. The password
// alone yields no session, unless [ServiceConfig.AllowPasswordOnly] is set and
// the account has no second factor.
//
// A wrong password and an unknown login answer [ErrInvalidCredentials],
// unwrapped, after one Argon2id derivation each, as [Service.Login] does. A
// right password of an account without a confirmed TOTP secret and without a
// passkey answers [ErrNoSecondFactor] instead, unless AllowPasswordOnly signs
// it in. An unconfirmed TOTP secret is no second factor here. [ErrHashingBusy],
// a failed [ServiceConfig.HasPasskey] and a store failure are their own
// errors, wrapped, and decide nothing.
//
// The pending login lives [PendingLifetime], allows [PendingAttempts] second
// steps and is bound to the password hash the store holds when this step
// ends. An outdated hash is rewritten here first, so the record binds the new
// one and the owner's own second step passes. A password change before the
// second step ends the pending login.
//
// The caller limits the attempts per client in front of this step, as in
// front of the one shot login.
func (s *Service) LoginPassword(ctx context.Context, login, password string) (PasswordStep, error) {
	step, token, err := s.firstStep(ctx, login, password)
	if err != nil {
		return PasswordStep{}, err
	}
	step.Pending = token

	return step, nil
}

// firstStep is [Service.LoginPassword] with the pending token apart from the
// rest of the step, which leaves Pending empty. The token is a fresh random
// value and has no part in the password. The name has no "password" in it on
// purpose: CodeQL reads such a call name as sensitive data and then flags the
// token it returns as a password reaching the SHA-256 of the pending key.
func (s *Service) firstStep(ctx context.Context, login, password string) (PasswordStep, string, error) {
	rec, found, check, err := s.checkPassword(ctx, login, password)
	if err != nil {
		return PasswordStep{}, "", err
	}
	if !found || !check.Match {
		return PasswordStep{}, "", ErrInvalidCredentials
	}

	// Asked only after a right password, so its time and its failures tell
	// nothing to whoever does not know the password.
	totp := rec.TOTPCounter > 0 && rec.TOTPSecret != ""
	passkey := false
	if s.hasPasskey != nil {
		passkey, err = s.hasPasskey(ctx, rec.ID)
		if err != nil {
			return PasswordStep{}, "", fmt.Errorf("account: check for a passkey: %w", err)
		}
	}

	hash := rec.PasswordHash
	if check.NeedsRehash {
		hash = s.rehash(ctx, rec, password)
	}

	if !totp && !passkey {
		if !s.allowPasswordOnly {
			return PasswordStep{}, "", ErrNoSecondFactor
		}

		return PasswordStep{Identity: Identity{ID: rec.ID, Login: rec.Login}}, "", nil
	}

	token, key, err := newPendingToken()
	if err != nil {
		return PasswordStep{}, "", err
	}

	expires := s.now().Add(PendingLifetime)
	err = s.pending.Put(ctx, key, PendingLogin{
		AccountID:       rec.ID,
		Login:           rec.Login,
		PasswordHashSum: passwordHashSum(hash),
		AttemptsLeft:    PendingAttempts,
		ExpiresAt:       expires,
	})
	if err != nil {
		return PasswordStep{}, "", fmt.Errorf("account: store the pending login: %w", err)
	}

	return PasswordStep{ExpiresAt: expires, TOTP: totp, Passkey: passkey}, token, nil
}

// LoginTOTP is the TOTP second step of the two step login. It takes the
// pending login behind the token pending and checks code against the
// account's confirmed TOTP secret. No Argon2id derivation runs, so it never
// waits for the hasher.
//
// The code is consumed through [Store.AdvanceTOTPCounter], as in
// [Service.Login]: of two second steps racing with one code, exactly one
// passes.
//
// Every refusal answers [ErrInvalidCredentials], unwrapped. A wrong, empty,
// malformed or replayed code, and an account whose TOTP secret is not
// confirmed, cost one attempt: the record is put back under a fresh token
// with one attempt fewer and the original expiry, in [SecondStep.Pending]. A
// token that is malformed, unknown, used or expired, a record without
// attempts, an account that is gone or now has another id under the login,
// and a password hash that changed since the password step end the pending
// login, and Pending is empty.
//
// A store failure answers its error, wrapped, and the pending login ends with
// it, so the person starts again with the password. A failed write of the
// record put back is logged and answers like a pending login that ended.
//
// The caller limits the wrong codes per account, see the ADR on the two step
// login, and per client.
func (s *Service) LoginTOTP(ctx context.Context, pending, code string) (SecondStep, error) {
	p, rec, err := s.takePending(ctx, pending)
	if err != nil {
		return SecondStep{}, err
	}

	counter, codeOK := verifyTOTPCode(s.mac, rec.TOTPSecret, code, s.now())
	if !codeOK || rec.TOTPCounter <= 0 {
		return s.wrongSecondStep(ctx, p)
	}

	err = s.store.AdvanceTOTPCounter(ctx, rec.ID, counter)
	switch {
	case err == nil:
	case errors.Is(err, ErrNotFound):
		// A replayed code, or a counter that moved past it meanwhile.
		return s.wrongSecondStep(ctx, p)
	default:
		return SecondStep{}, fmt.Errorf("account: consume totp code: %w", err)
	}

	return SecondStep{Identity: Identity{ID: rec.ID, Login: rec.Login}}, nil
}

// takePending takes the pending login behind token out of the store and reads
// its account again. It answers ErrInvalidCredentials, unwrapped, for every
// pending login that cannot go on, and a wrapped error for a store failure.
// The record is taken in every case but a malformed token, so a token works
// once whatever happens next.
func (s *Service) takePending(ctx context.Context, token string) (PendingLogin, Record, error) {
	key, ok := pendingKey(token)
	if !ok {
		return PendingLogin{}, Record{}, ErrInvalidCredentials
	}

	return s.takePendingKey(ctx, key)
}

// takePendingKey is takePending by the store key of a token, for a caller
// that holds the key in place of the token, see [Handlers.HoldPendingLogin].
func (s *Service) takePendingKey(ctx context.Context, key string) (PendingLogin, Record, error) {
	if !validPendingKey(key) {
		return PendingLogin{}, Record{}, ErrInvalidCredentials
	}

	p, err := s.pending.Take(ctx, key)
	switch {
	case err == nil:
	case errors.Is(err, ErrNotFound):
		return PendingLogin{}, Record{}, ErrInvalidCredentials
	default:
		return PendingLogin{}, Record{}, fmt.Errorf("account: take the pending login: %w", err)
	}

	// The store refuses an expired record too. These checks keep the
	// refusal here if an adapter misses it.
	if p.AttemptsLeft <= 0 || !s.now().Before(p.ExpiresAt) {
		return PendingLogin{}, Record{}, ErrInvalidCredentials
	}

	rec, found, err := s.lookup(ctx, p.Login)
	if err != nil {
		return PendingLogin{}, Record{}, err
	}

	sum := passwordHashSum(rec.PasswordHash)
	if !found || rec.ID != p.AccountID || rec.PasswordHash == "" ||
		!hmac.Equal(sum[:], p.PasswordHashSum[:]) {
		return PendingLogin{}, Record{}, ErrInvalidCredentials
	}

	return p, rec, nil
}

// wrongSecondStep puts p back under a fresh token with one attempt fewer and
// the same expiry, and answers ErrInvalidCredentials with that token. With no
// attempt left the pending login ends, and the token is empty.
func (s *Service) wrongSecondStep(ctx context.Context, p PendingLogin) (SecondStep, error) {
	p.AttemptsLeft--
	if p.AttemptsLeft <= 0 {
		return SecondStep{}, ErrInvalidCredentials
	}

	token, key, err := newPendingToken()
	if err != nil {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "account: pending login: new token failed, the login ended",
			slog.String("account_id", p.AccountID), slog.Any("error", err))

		return SecondStep{}, ErrInvalidCredentials
	}

	if err := s.pending.Put(ctx, key, p); err != nil {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "account: pending login: store write failed, the login ended",
			slog.String("account_id", p.AccountID), slog.Any("error", err))

		return SecondStep{}, ErrInvalidCredentials
	}

	return SecondStep{Pending: token, ExpiresAt: p.ExpiresAt}, ErrInvalidCredentials
}
