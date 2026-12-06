// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/ostendorf-cloud/govue/api"
)

// The name of the pending login cookie, which holds the token of a pending
// login between the password step and the second step. The __Host- prefix
// makes a browser refuse it unless it is Secure, host only and on path /, so
// a sibling subdomain cannot plant one. Without TLS the prefix is dropped with
// the Secure attribute, see [HandlerConfig.AllowPlainHTTP].
const (
	PendingCookieName      = "__Host-govue-login-pending"
	PlainPendingCookieName = "govue-login-pending"
)

// CodeNoSecondFactor is the code of a right password of an account with no
// usable second factor, when [ServiceConfig.AllowPasswordOnly] is off. Only
// whoever knows the password gets it, see [ErrNoSecondFactor].
const CodeNoSecondFactor = "no_second_factor"

const (
	messageNoSecondFactor  = "the account has no second factor"
	messageNoRecoveryCodes = "recovery codes are not offered"
)

// PasswordLoginRequest is the body of [Handlers.LoginPassword].
type PasswordLoginRequest struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

// PasswordStepResult is the 200 body of [Handlers.LoginPassword]. Fields may
// be added in a later release, so a client reads the names it knows and
// ignores the rest.
type PasswordStepResult struct {
	// Login is the signed in login when the password alone signed in, which
	// only [ServiceConfig.AllowPasswordOnly] allows. Empty otherwise.
	Login string `json:"login,omitempty"`

	// SecondStep is true when a second step has to finish the login. The
	// pending login cookie is set then, and no session is started.
	SecondStep bool `json:"second_step"`

	// TOTP reports that [Handlers.LoginTOTP] can finish the login.
	TOTP bool `json:"totp"`

	// Passkey reports that the passkey second step can finish the login.
	Passkey bool `json:"passkey"`
}

// SecondStepRequest is the body of [Handlers.LoginTOTP] and
// [Handlers.LoginRecovery]: the code from the authenticator app, or one
// recovery code as the person typed it. The pending login comes from its
// cookie, never from the body.
type SecondStepRequest struct {
	Code string `json:"code"`
}

// RecoveryLoginResult is the 200 body of [Handlers.LoginRecovery]. Fields may
// be added in a later release.
type RecoveryLoginResult struct {
	Login string `json:"login"`

	// RecoveryCodesLeft is how many recovery codes the account holds after
	// this one, so the form can ask for a new set, and -1 when counting them
	// failed.
	RecoveryCodesLeft int `json:"recovery_codes_left"`
}

// RecoveryCodesRequest is the body of [Handlers.ReplaceRecoveryCodes].
type RecoveryCodesRequest struct {
	Password string `json:"password"`
}

// RecoveryCodesResult is the 200 body of [Handlers.ReplaceRecoveryCodes]: the
// new set, shown once. The server keeps their hashes only.
type RecoveryCodesResult struct {
	Codes []string `json:"codes"`
}

// LoginPassword is the password step of the two step login over
// [Service.LoginPassword]. On a right password it sets the pending login
// cookie and answers 200 with a [PasswordStepResult] that names the second
// steps on offer. It starts no session then. When
// [ServiceConfig.AllowPasswordOnly] signs an account with no second factor in
// on its password, it starts the session through [HandlerConfig.StartSession]
// and answers with the login and SecondStep false.
//
// A wrong password and an unknown login answer 401 with the one body of a
// failed login. A right password of an account with no usable second factor
// answers 403 with [CodeNoSecondFactor], which tells it apart from a wrong
// one by design. A server without hashing capacity answers 503 with
// Retry-After. Every other failure is an opaque 500.
//
// [HandlerConfig.Ceiling] runs as in [Handlers.Login]. The step costs one
// Argon2id derivation, so the route needs a per client rate limit in front of
// it, like the one shot login.
func (h *Handlers) LoginPassword() http.Handler {
	return h.post(func(w http.ResponseWriter, r *http.Request) error {
		var req PasswordLoginRequest
		if err := h.decode(r, &req); err != nil {
			return err
		}

		if err := h.takeCeiling(r, req.Login, true); err != nil {
			return err
		}

		step, err := h.service.LoginPassword(r.Context(), req.Login, req.Password)
		switch {
		case err == nil:
		case errors.Is(err, ErrNoSecondFactor):
			return api.New(http.StatusForbidden, CodeNoSecondFactor, messageNoSecondFactor)
		default:
			return credentialsError(err)
		}

		if step.Pending == "" {
			h.clearPending(w)
			if err := h.startSession(w, r, step.Identity); err != nil {
				return err
			}

			return api.Write(w, http.StatusOK, PasswordStepResult{Login: step.Identity.Login})
		}

		h.setPending(w, step.Pending, step.ExpiresAt)

		return api.Write(w, http.StatusOK, PasswordStepResult{
			SecondStep: true,
			TOTP:       step.TOTP,
			Passkey:    step.Passkey,
		})
	})
}

// LoginTOTP is the TOTP second step over [Service.LoginTOTP]. It reads the
// pending login from its cookie and the code from a [SecondStepRequest]. On
// success it clears the cookie, starts the session through
// [HandlerConfig.StartSession] and answers 200 with a [LoginResult].
//
// Every refused second step answers 401 with the one body of a failed login:
// a missing, unknown, used or expired pending login, a wrong, empty, malformed
// or replayed code and an account that changed since the password step. A
// wrong code sets the cookie to the pending login put back with one attempt
// fewer. A pending login that ended clears it.
//
// With [HandlerConfig.AccountLimiter] the budget of [SecondFactorKey] is
// peeked first. An account over its budget answers 429 with Retry-After, and
// the pending login keeps its attempts under a fresh cookie. A token is taken
// only after a wrong code. A store failure ends the pending login and answers
// an opaque 500.
//
// The route needs a per client rate limit in front of it, like every login
// route.
func (h *Handlers) LoginTOTP() http.Handler {
	return h.post(func(w http.ResponseWriter, r *http.Request) error {
		step, err := h.secondStep(w, r, h.service.LoginTOTP)
		if err != nil {
			return err
		}

		return h.startAndAnswer(w, r, step.Identity)
	})
}

// LoginRecovery is the recovery code second step over [Service.LoginRecovery],
// for an owner who lost the other second factor. It reads the pending login
// from its cookie and one recovery code from a [SecondStepRequest]. On success
// every other session of the account has ended. It clears the cookie, starts
// the session through [HandlerConfig.StartSession] and answers 200 with a
// [RecoveryLoginResult].
//
// Refusals, the cookie and the budget of [SecondFactorKey], which it shares
// with [Handlers.LoginTOTP], work as there. When ending the other sessions
// fails, the code is used up, no session starts and the answer is an opaque
// 500. Without [ServiceConfig.Recovery] it answers 404 before reading the body
// and leaves the pending login as it was.
func (h *Handlers) LoginRecovery() http.Handler {
	return h.post(func(w http.ResponseWriter, r *http.Request) error {
		if h.service.recovery == nil {
			return api.NotFound(messageNoRecoveryCodes)
		}

		step, err := h.secondStep(w, r, h.service.LoginRecovery)
		if err != nil {
			return err
		}

		if err := h.startSession(w, r, step.Identity); err != nil {
			return err
		}

		return api.Write(w, http.StatusOK, RecoveryLoginResult{
			Login:             step.Identity.Login,
			RecoveryCodesLeft: step.RecoveryCodesLeft,
		})
	})
}

// ReplaceRecoveryCodes makes a new set of recovery codes for the logged in
// account over [Service.ReplaceRecoveryCodes], gated on its password, and
// answers 200 with a [RecoveryCodesResult]. Every code of the earlier set
// stops working.
//
// A request without a session answers 401, a wrong password 403 with
// [CodeInvalidCredentials], a server without hashing capacity 503, and every
// other failure an opaque 500 that replaced nothing. Without
// [ServiceConfig.Recovery] it answers 404 before anything else.
//
// With [HandlerConfig.AccountLimiter] the budget of [WrongPasswordKey] is
// peeked before the derivation and taken only after a wrong password, as in
// [Handlers.ChangePassword]. The route needs a per client rate limit in front
// of it too.
func (h *Handlers) ReplaceRecoveryCodes() http.Handler {
	return h.post(func(w http.ResponseWriter, r *http.Request) error {
		if h.service.recovery == nil {
			return api.NotFound(messageNoRecoveryCodes)
		}

		id, ok, err := h.current(r)
		if err != nil {
			return api.Unavailable("session store is unavailable").WithCause(err)
		}
		if !ok {
			return api.Unauthenticated("log in first")
		}

		var req RecoveryCodesRequest
		if err := h.decode(r, &req); err != nil {
			return err
		}

		var budgetKey string
		if h.limiter != nil {
			budgetKey = WrongPasswordKey(id.ID)
			if allowed, wait := h.limiter.Peek(budgetKey); !allowed {
				return api.TooManyRequests(wait)
			}
		}

		codes, err := h.service.ReplaceRecoveryCodes(r.Context(), id, req.Password)
		switch {
		case err == nil:
			return api.Write(w, http.StatusOK, RecoveryCodesResult{Codes: codes})
		case errors.Is(err, ErrInvalidCredentials):
			if h.limiter != nil {
				// Take reports a race lost to a concurrent attempt, and the
				// refusal stands either way.
				_, _ = h.limiter.Take(budgetKey)
			}

			return api.New(http.StatusForbidden, CodeInvalidCredentials, messageWrongCurrent)
		case errors.Is(err, ErrHashingBusy):
			return busy()
		default:
			return api.Internal(err)
		}
	})
}

// secondStep runs one second step: the body, the cookie, the budget of
// SecondFactorKey and the call. It sets or clears the cookie for every
// outcome and returns the step only on success, with the cookie cleared.
func (h *Handlers) secondStep(w http.ResponseWriter, r *http.Request,
	step func(ctx context.Context, pending, code string) (SecondStep, error),
) (SecondStep, error) {
	ctx := r.Context()

	var req SecondStepRequest
	if err := h.decode(r, &req); err != nil {
		return SecondStep{}, err
	}

	cookie, err := r.Cookie(h.pendingName)
	if err != nil || cookie.Value == "" {
		return SecondStep{}, invalidCredentials()
	}
	token := cookie.Value

	var budgetKey string
	if h.limiter != nil {
		// The account is known only from the pending login. Holding it
		// takes the record and puts it back unchanged under a fresh token,
		// so a refused peek costs no attempt.
		held, err := h.service.holdPending(ctx, token)
		if err != nil {
			return SecondStep{}, h.endedPending(w, err)
		}
		token = held.token

		budgetKey = SecondFactorKey(held.accountID)
		if allowed, wait := h.limiter.Peek(budgetKey); !allowed {
			h.setPending(w, held.token, held.expiresAt)

			return SecondStep{}, api.TooManyRequests(wait)
		}
	}

	res, err := step(ctx, token, req.Code)
	switch {
	case err == nil:
		h.clearPending(w)

		return res, nil
	case errors.Is(err, ErrInvalidCredentials):
		if h.limiter != nil {
			// The hold passed every check, but the step takes the record
			// again, so this refusal is a wrong code or a pending login
			// that ended in between (expired, or the password changed). A
			// token is taken in both cases. Take reports a race lost to a
			// concurrent attempt, and the refusal stands either way.
			_, _ = h.limiter.Take(budgetKey)
		}
		if res.Pending != "" {
			h.setPending(w, res.Pending, res.ExpiresAt)
		} else {
			h.clearPending(w)
		}

		return SecondStep{}, invalidCredentials()
	default:
		return SecondStep{}, h.endedPending(w, err)
	}
}

// endedPending clears the cookie of a pending login that ended with err and
// maps err to the answer: the one refusal, or an opaque 500.
func (h *Handlers) endedPending(w http.ResponseWriter, err error) error {
	h.clearPending(w)

	if errors.Is(err, ErrInvalidCredentials) {
		return invalidCredentials()
	}

	return api.Internal(err)
}

// setPending sets the pending login cookie to token until expires.
func (h *Handlers) setPending(w http.ResponseWriter, token string, expires time.Time) {
	left := expires.Sub(h.service.now())
	if left <= 0 {
		h.clearPending(w)

		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     h.pendingName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int((left + time.Second - 1) / time.Second),
		HttpOnly: true,
		Secure:   h.pendingSecure,
		SameSite: http.SameSiteStrictMode,
	})
}

// clearPending clears the pending login cookie.
func (h *Handlers) clearPending(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     h.pendingName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   h.pendingSecure,
		SameSite: http.SameSiteStrictMode,
	})
}

// invalidCredentials is the one answer of a refused login or second step.
func invalidCredentials() error {
	return api.New(http.StatusUnauthorized, CodeInvalidCredentials, messageInvalidCredentials)
}

// heldPending is a pending login put back under a fresh token by
// holdPending.
type heldPending struct {
	token     string
	key       string
	accountID string
	expiresAt time.Time
}

// holdPending takes the pending login behind token, checks it as a second
// step does, and puts it back unchanged, with the same attempts and the same
// expiry, under a fresh token. It lets a caller learn the account of a
// pending login before it spends an attempt of it.
//
// A pending login that cannot go on answers ErrInvalidCredentials, unwrapped,
// and a store failure its error, wrapped. Both end the pending login. A failed
// write of the record put back is logged and answers like a pending login
// that ended, as a wrong second step does.
func (s *Service) holdPending(ctx context.Context, token string) (heldPending, error) {
	p, _, err := s.takePending(ctx, token)
	if err != nil {
		return heldPending{}, err
	}

	fresh, key, err := newPendingToken()
	if err != nil {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "account: pending login: new token failed, the login ended",
			slog.String("account_id", p.AccountID), slog.Any("error", err))

		return heldPending{}, ErrInvalidCredentials
	}

	if err := s.pending.Put(ctx, key, p); err != nil {
		s.logger.LogAttrs(ctx, slog.LevelWarn, "account: pending login: store write failed, the login ended",
			slog.String("account_id", p.AccountID), slog.Any("error", err))

		return heldPending{}, ErrInvalidCredentials
	}

	return heldPending{token: fresh, key: key, accountID: p.AccountID, expiresAt: p.ExpiresAt}, nil
}
