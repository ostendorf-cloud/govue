// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
)

// RecoveryCodeCount is how many codes one set of recovery codes holds.
const RecoveryCodeCount = 10

// recoveryCodeBytes is the length of a recovery code before encoding, 80
// random bits.
const recoveryCodeBytes = 10

// recoveryCodeLen is the length of a normalised recovery code, the unpadded
// base32 encoding of recoveryCodeBytes.
const recoveryCodeLen = 16

// maxRecoveryInput is the most bytes a typed recovery code may have. A longer
// input is refused before any other work on it.
const maxRecoveryInput = 64

// recoveryCodeDomain separates the hash of a recovery code from every other
// hash this package makes.
const recoveryCodeDomain = "govue/account/recovery-code/v1"

// recoveryEncoding is RFC 4648 base32 without padding. Ten bytes are exactly
// sixteen characters, so no padding and no modulo bias arise.
var recoveryEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// ErrRecoveryNotConfigured is what [Service.LoginRecovery] and
// [Service.ReplaceRecoveryCodes] answer when [ServiceConfig.Recovery] is not
// set. It decides nothing about a login: a product without recovery codes
// mounts no recovery route.
var ErrRecoveryNotConfigured = errors.New("account: recovery codes are not configured")

// RecoveryStore keeps the recovery codes of the accounts, as hashes only. It
// is optional and apart from [Store], so an adapter of a product that offers
// no recovery codes stays as it is. [ServiceConfig.Recovery] sets it.
//
// A hash is SHA-256 over a fixed domain string, the account id and the code.
// The store keeps it as 32 opaque bytes and never sees a code. Every method
// acts on the codes of the one account id it gets, and a hash of one account
// never matches under another id.
//
// An implementation is safe for concurrent use. It returns [ErrNotFound],
// wrapped or not, where a method says so. Any other error is a failure of the
// store. RunRecovery of the accounttest package is the conformance suite every
// such store runs.
type RecoveryStore interface {
	// ReplaceRecoveryCodes replaces every stored code of the account with
	// hashes, in one step: afterwards exactly hashes are left, and no code of
	// an earlier set matches. An empty hashes removes every code. In SQL that
	// is a DELETE and an INSERT in one transaction. The hashes are distinct.
	ReplaceRecoveryCodes(ctx context.Context, accountID string, hashes [][sha256.Size]byte) error

	// UseRecoveryCode deletes the stored code of the account whose hash is
	// hash, and returns ErrNotFound when the account holds no such code. The
	// match and the delete are one statement, a conditional DELETE in SQL.
	// That is what makes a code single use: of two calls racing with one
	// hash, exactly one returns nil. Reading the codes and then deleting one
	// cannot do that.
	UseRecoveryCode(ctx context.Context, accountID string, hash [sha256.Size]byte) error

	// RecoveryCodesLeft returns how many unused codes the account holds, zero
	// for an account with none or an id the store does not hold.
	RecoveryCodesLeft(ctx context.Context, accountID string) (int, error)
}

// recoveryCodeHash is the stored hash of the normalised code of the account
// with id: SHA-256 over the domain string, a zero byte, the length of id as
// four bytes big endian, id and code. The length keeps two ids apart whose
// bytes would otherwise run into the code.
func recoveryCodeHash(id, code string) [sha256.Size]byte {
	b := make([]byte, 0, len(recoveryCodeDomain)+1+4+len(id)+len(code))
	b = append(b, recoveryCodeDomain...)
	b = append(b, 0)
	// An account id is far shorter than 4 GiB, so the length fits.
	b = binary.BigEndian.AppendUint32(b, uint32(len(id)))
	b = append(b, id...)
	b = append(b, code...)

	return sha256.Sum256(b)
}

// normaliseRecoveryCode turns a typed code into the form that is hashed. Input
// longer than maxRecoveryInput is refused first. Then ASCII letters become
// upper case and only '-' and ' ' are dropped. Any other character outside the
// base32 alphabet, and any length but sixteen afterwards, refuse the code.
func normaliseRecoveryCode(input string) (string, bool) {
	if len(input) > maxRecoveryInput {
		return "", false
	}

	out := make([]byte, 0, recoveryCodeLen)
	for i := range len(input) {
		c := input[i]
		switch {
		case c == '-' || c == ' ':
			continue
		case 'a' <= c && c <= 'z':
			c -= 'a' - 'A'
		case 'A' <= c && c <= 'Z', '2' <= c && c <= '7':
		default:
			return "", false
		}

		if len(out) == recoveryCodeLen {
			return "", false
		}
		out = append(out, c)
	}

	if len(out) != recoveryCodeLen {
		return "", false
	}

	return string(out), true
}

// newRecoveryCodes reads RecoveryCodeCount codes from r and returns them
// normalised. A read error fails it, with no fallback.
func newRecoveryCodes(r io.Reader) ([]string, error) {
	codes := make([]string, 0, RecoveryCodeCount)
	raw := make([]byte, recoveryCodeBytes)
	for range RecoveryCodeCount {
		if _, err := io.ReadFull(r, raw); err != nil {
			return nil, fmt.Errorf("account: read recovery code: %w", err)
		}
		codes = append(codes, recoveryEncoding.EncodeToString(raw))
	}

	return codes, nil
}

// groupRecoveryCode writes a normalised code in groups of four, joined by '-',
// the form a person is shown. Normalisation drops the '-' again.
func groupRecoveryCode(code string) string {
	var b strings.Builder
	for i := 0; i < len(code); i += 4 {
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(code[i:min(i+4, len(code))])
	}

	return b.String()
}

// ReplaceRecoveryCodes makes a new set of [RecoveryCodeCount] recovery codes
// for the account behind id, after checking its password, and returns the
// codes once. Every code of the earlier set stops working. The codes are never
// stored and never read back out: the store holds their hashes only.
//
// Each code is 10 bytes from crypto/rand, written as 16 characters of RFC 4648
// base32 in groups of four, such as ABCD-EFGH-IJKL-MNOP. A read error of
// crypto/rand fails the call and nothing is replaced.
//
// The password is checked through [Service.VerifyPassword], with its answers:
// [ErrInvalidCredentials], unwrapped, for every refusal, and [ErrHashingBusy]
// or a wrapped store error when nothing was decided. A stolen session alone
// therefore cannot replace the owner's codes. The caller holds a session for
// id, and limits the wrong passwords with [WrongPasswordKey]: peek before the
// call, take only after ErrInvalidCredentials, as for [Service.ChangePassword].
//
// Without [ServiceConfig.Recovery] it answers [ErrRecoveryNotConfigured]
// before any work.
func (s *Service) ReplaceRecoveryCodes(ctx context.Context, id Identity, password string) ([]string, error) {
	if s.recovery == nil {
		return nil, ErrRecoveryNotConfigured
	}

	if err := s.VerifyPassword(ctx, id, password); err != nil {
		return nil, err
	}

	codes, err := newRecoveryCodes(rand.Reader)
	if err != nil {
		return nil, err
	}

	hashes := make([][sha256.Size]byte, len(codes))
	shown := make([]string, len(codes))
	for i, code := range codes {
		hashes[i] = recoveryCodeHash(id.ID, code)
		shown[i] = groupRecoveryCode(code)
	}

	if err := s.recovery.ReplaceRecoveryCodes(ctx, id.ID, hashes); err != nil {
		return nil, fmt.Errorf("account: store the recovery codes: %w", err)
	}

	return shown, nil
}

// LoginRecovery is the recovery code second step of the two step login, for
// an owner who lost the other second factor. It takes the pending login
// behind the token pending and consumes code through
// [RecoveryStore.UseRecoveryCode]: of two second steps racing with one code,
// exactly one passes. A check costs one SHA-256 and no Argon2id derivation,
// so it never waits for the hasher.
//
// On success the code is used up first, then every session of the account
// ends through [ServiceConfig.EndSessions], and only then the caller may start
// the new session. [SecondStep.RecoveryCodesLeft] tells how many codes are
// left, so the form can ask for a new set. Each use logs at Warn with the
// account id and the codes left, never the code, and calls
// [ServiceConfig.OnRecoveryCodeUsed] when it is set.
//
// When ending the sessions fails, the answer is that error, wrapped, with no
// identity: the caller starts no session. The code stays used, and the failure
// is logged at Warn. A failure to count the codes left after the use is logged
// at Warn and still signs in, with RecoveryCodesLeft -1 for unknown.
//
// Every refusal answers [ErrInvalidCredentials], unwrapped, as
// [Service.LoginTOTP] does. A wrong, empty, malformed, used or foreign code
// costs one attempt and puts the record back under a fresh token, in
// [SecondStep.Pending]. Input over 64 bytes is refused before any other work
// on the code. A token that is malformed, unknown, used or expired, a record
// without attempts, an account that is gone or now has another id, and a
// password hash that changed since the password step end the pending login. A
// store failure answers its error, wrapped, and ends the pending login.
//
// The caller limits the wrong codes per account with the budget it shares
// with the TOTP step, see the ADR on the two step login, and per client.
//
// Without [ServiceConfig.Recovery] it answers [ErrRecoveryNotConfigured]
// before any work, and the pending login stays as it was.
func (s *Service) LoginRecovery(ctx context.Context, pending, code string) (SecondStep, error) {
	if s.recovery == nil {
		return SecondStep{}, ErrRecoveryNotConfigured
	}

	p, rec, err := s.takePending(ctx, pending)
	if err != nil {
		return SecondStep{}, err
	}

	normal, ok := normaliseRecoveryCode(code)
	if !ok {
		return s.wrongSecondStep(ctx, p)
	}

	err = s.recovery.UseRecoveryCode(ctx, rec.ID, recoveryCodeHash(rec.ID, normal))
	switch {
	case err == nil:
	case errors.Is(err, ErrNotFound):
		return s.wrongSecondStep(ctx, p)
	default:
		return SecondStep{}, fmt.Errorf("account: use recovery code: %w", err)
	}

	id := Identity{ID: rec.ID, Login: rec.Login}

	endErr := s.endAllSessions(ctx, rec.ID)
	if endErr != nil {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "account: recovery code used, but ending the sessions failed",
			slog.String("account_id", rec.ID), slog.Any("error", endErr))
	}

	left, countErr := s.recovery.RecoveryCodesLeft(ctx, rec.ID)
	if countErr != nil {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "account: recovery code used, counting the codes left failed",
			slog.String("account_id", rec.ID), slog.Any("error", countErr))
	} else {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "account: recovery code used",
			slog.String("account_id", rec.ID), slog.Int("recovery_codes_left", left))
	}

	if countErr != nil {
		left = -1
	}

	s.notifyRecoveryUsed(ctx, id, left)

	if endErr != nil {
		return SecondStep{}, fmt.Errorf("account: end sessions after a recovery code: %w", endErr)
	}

	return SecondStep{Identity: id, RecoveryCodesLeft: left}, nil
}

// notifyRecoveryUsed calls [ServiceConfig.OnRecoveryCodeUsed] when it is set.
// The call runs on its own goroutine under the EndSessions timeout, detached
// from the cancellation of ctx, so a client that hangs up does not stop the
// owner from being told. notifyRecoveryUsed waits for the call or the timeout,
// whichever comes first: a callback that hangs costs the login the timeout and
// keeps its goroutine until it returns. A panic of the callback is recovered
// and logged at Warn by its Go type, never its value.
func (s *Service) notifyRecoveryUsed(ctx context.Context, id Identity, left int) {
	if s.onRecoveryUsed == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.endTimeout)
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if v := recover(); v != nil {
				s.logger.LogAttrs(ctx, slog.LevelWarn, "account: OnRecoveryCodeUsed panicked",
					slog.String("account_id", id.ID), slog.String("panic_type", fmt.Sprintf("%T", v)))
			}
		}()

		s.onRecoveryUsed(ctx, id, left)
	}()

	select {
	case <-done:
	case <-ctx.Done():
		s.logger.LogAttrs(ctx, slog.LevelWarn, "account: OnRecoveryCodeUsed did not return in time",
			slog.String("account_id", id.ID))
	}
}
