// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package passkey

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/logging"
)

const messageNoSecondStep = "no passkey second step"

// secondFactorState is the Data of a [CeremonySecondFactor] challenge: the
// library's state and the reference to the pending login that
// [SecondStep.HoldPendingLogin] returned. The reference is a hash of the
// pending token, never the token, so a dump of the challenge store yields no
// usable cookie.
type secondFactorState struct {
	Session webauthn.SessionData `json:"session"`
	Pending string               `json:"pending"`
}

// SecondFactorBegin starts the passkey second step of a pending login of the
// two step login and answers 200 with a [BeginResult] and the challenge
// cookie. It needs [Config.SecondStep], else it answers 404.
//
// It reads the pending login through [SecondStep.HoldPendingLogin], which
// puts it back under a fresh token with the same attempts and expiry and sets
// the pending cookie to it, so a dialog the person cancels costs nothing.
// The options require user verification and list only the passkeys of the
// pending account.
//
// No pending login, one that cannot go on and an account without a passkey
// answer 401 with [account.CodeInvalidCredentials] and the one body of a
// refused passkey login. A store failure is a 500.
func (h *Handlers) SecondFactorBegin() http.Handler {
	return h.handle(http.MethodPost, func(w http.ResponseWriter, r *http.Request) error {
		if h.cfg.SecondStep == nil {
			return api.NotFound(messageNoSecondStep)
		}
		var req BeginRequest
		if err := h.decode(r, &req); err != nil {
			return err
		}

		refused := h.refusedSecondFactor(r)

		accountID, ref, err := h.cfg.SecondStep.HoldPendingLogin(w, r)
		switch {
		case errors.Is(err, account.ErrInvalidCredentials):
			return refused(errors.New("no pending login"))
		case err != nil:
			return api.Internal(fmt.Errorf("passkey: hold the pending login: %w", err))
		}

		stored, err := h.cfg.Store.Credentials(r.Context(), accountID)
		if err != nil {
			return api.Internal(fmt.Errorf("passkey: list credentials: %w", err))
		}
		if len(stored) == 0 {
			return refused(errors.New("the pending account has no passkey"))
		}
		creds, err := libraryCredentials(stored)
		if err != nil {
			return api.Internal(err)
		}
		handle, err := userHandle(stored)
		if err != nil {
			return api.Internal(err)
		}

		// BeginLogin lists the account's credentials as the allowed ones, and
		// the finish refuses any other.
		assertion, session, err := h.wa.BeginLogin(
			&user{handle: handle, creds: creds},
			webauthn.WithUserVerification(protocol.VerificationRequired),
		)
		if err != nil {
			return api.Internal(fmt.Errorf("passkey: begin second factor: %w", err))
		}

		data, err := json.Marshal(secondFactorState{Session: *session, Pending: ref})
		if err != nil {
			return api.Internal(fmt.Errorf("passkey: encode session: %w", err))
		}
		if err := h.putChallengeData(w, r, CeremonySecondFactor, accountID, data); err != nil {
			return err
		}

		return api.Write(w, http.StatusOK, BeginResult{PublicKey: assertion.Response})
	})
}

// SecondFactorFinish verifies the assertion against the challenge of
// [Handlers.SecondFactorBegin], finishes the pending login through
// [SecondStep.FinishPendingLogin], starts a session through
// [Config.StartSession] and answers 200 with an [account.LoginResult]. It
// needs [Config.SecondStep], else it answers 404.
//
// The challenge is taken and its cookie cleared first, then the pending
// login is taken and checked again: its expiry, its attempts, its account
// and the password hash it is bound to. On success the pending cookie is
// cleared as well.
//
// Every refusal answers 401 with [account.CodeInvalidCredentials] and the one
// body of a refused passkey login. A missing, used or expired challenge and
// one of a registration or a discoverable login leave the pending login as it
// is. A pending login that cannot go on ends. A wrong assertion costs one
// attempt, as a wrong TOTP code does: a malformed credential, a passkey of
// another account or one the challenge did not list, a bad signature, no
// user verification, a wrong origin or RP id hash and a sign count that did
// not move forward. The pending login goes back under a fresh token with one
// attempt fewer, and the pending cookie is set to it.
//
// A failed passkey second step neither peeks nor takes a budget of
// [account.SecondFactorKey]. A store or a session failure is a 500 and ends
// the pending login.
func (h *Handlers) SecondFactorFinish() http.Handler {
	return h.handle(http.MethodPost, func(w http.ResponseWriter, r *http.Request) error {
		if h.cfg.SecondStep == nil {
			return api.NotFound(messageNoSecondStep)
		}
		challenge, found, err := h.takeChallenge(w, r)
		if err != nil {
			return err
		}
		var req LoginFinishRequest
		if err := h.decode(r, &req); err != nil {
			return err
		}

		refused := h.refusedSecondFactor(r)

		if !found || challenge.Ceremony != CeremonySecondFactor || challenge.AccountID == "" {
			return refused(errors.New("no matching second factor challenge"))
		}
		var state secondFactorState
		if err := json.Unmarshal(challenge.Data, &state); err != nil {
			return refused(fmt.Errorf("passkey: decode session: %w", err))
		}

		var cause error
		verify := func(ctx context.Context, id account.Identity) (bool, error) {
			refusal, err := h.verifySecondFactor(ctx, id, challenge.AccountID, state.Session, req.Credential)
			cause = refusal

			return refusal == nil && err == nil, err
		}

		who, err := h.cfg.SecondStep.FinishPendingLogin(w, r, state.Pending, verify)
		switch {
		case errors.Is(err, account.ErrInvalidCredentials):
			if cause == nil {
				cause = errors.New("no pending login")
			}

			return refused(cause)
		case err != nil:
			return api.Internal(fmt.Errorf("passkey: finish the pending login: %w", err))
		}

		if err := h.cfg.StartSession(r.Context(), w, r, who); err != nil {
			return api.Internal(fmt.Errorf("passkey: start session: %w", err))
		}

		return api.Write(w, http.StatusOK, account.LoginResult{Login: who.Login})
	})
}

// verifySecondFactor checks the assertion raw for the pending account id.
// refusal is the cause of a wrong assertion, and nil when it passed. err is a
// store failure, which decides nothing about the passkey.
func (h *Handlers) verifySecondFactor(ctx context.Context, id account.Identity, challenged string,
	session webauthn.SessionData, raw json.RawMessage,
) (refusal, err error) {
	if id.ID != challenged {
		return errors.New("the pending login is of another account"), nil
	}

	parsed, err := protocol.ParseCredentialRequestResponseBytes(raw)
	if err != nil {
		return err, nil
	}

	stored, err := h.cfg.Store.Credentials(ctx, id.ID)
	if err != nil {
		return nil, fmt.Errorf("passkey: list credentials: %w", err)
	}
	if len(stored) == 0 {
		return errors.New("the pending account has no passkey"), nil
	}
	creds, err := libraryCredentials(stored)
	if err != nil {
		return nil, err
	}
	// The stored handle, not the one of the challenge: ValidateLogin refuses a
	// session begun for a handle the account no longer has.
	handle, err := userHandle(stored)
	if err != nil {
		return nil, err
	}

	cred, err := h.wa.ValidateLogin(&user{handle: handle, name: id.Login, creds: creds}, session, parsed)
	if err != nil {
		return err, nil
	}
	if cred.Authenticator.CloneWarning {
		return errors.New("sign count did not move forward"), nil
	}

	var old *Credential
	for i := range stored {
		if bytes.Equal(stored[i].ID, cred.ID) {
			old = &stored[i]
		}
	}
	if old == nil || old.AccountID != id.ID {
		return errors.New("credential not in the account's list"), nil
	}

	data, err := json.Marshal(cred)
	if err != nil {
		return nil, fmt.Errorf("passkey: encode credential: %w", err)
	}
	next := *old
	next.SignCount = cred.Authenticator.SignCount
	next.LastUsedAt = h.cfg.Now()
	next.Data = data
	switch err := h.cfg.Store.UpdateCredential(ctx, next, old.SignCount); {
	case errors.Is(err, ErrNotFound):
		// Another login with the same counter value won the race.
		return err, nil
	case err != nil:
		return nil, fmt.Errorf("passkey: update credential: %w", err)
	}

	return nil, nil
}

// refusedSecondFactor returns the one refusal of the passkey second step. The
// cause goes to the debug log only, and holds no cookie value.
func (h *Handlers) refusedSecondFactor(r *http.Request) func(cause error) error {
	return func(cause error) error {
		logging.FromContext(r.Context()).DebugContext(r.Context(),
			"passkey: second factor refused", "error", cause.Error())

		return api.New(http.StatusUnauthorized, account.CodeInvalidCredentials, messageInvalidLogin)
	}
}
