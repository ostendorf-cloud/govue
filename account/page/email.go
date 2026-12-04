// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package page

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net/http"
	netmail "net/mail"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ostendorf-cloud/govue/account"
	"github.com/ostendorf-cloud/govue/api"
	"github.com/ostendorf-cloud/govue/mail"
)

const (
	// CodeTokenInvalid is the one code of a confirmation token that is
	// unknown, expired, used or no longer fits the account.
	CodeTokenInvalid = "token_invalid"

	// DetailRequired is the detail of an empty new address, under the detail
	// key "new_email". The five Detail codes match the field codes of the
	// contact form and the waitlist.
	DetailRequired = "required"

	// DetailTooLong is the detail of a new address over 254 runes.
	DetailTooLong = "too_long"

	// DetailInvalidChars is the detail of a new address with a control
	// character, a format character or invalid UTF-8.
	DetailInvalidChars = "invalid_chars"

	// DetailNonASCII is the detail of a new address with a non ASCII rune.
	DetailNonASCII = "non_ascii_email"

	// DetailInvalid is the detail of a new address that is not one plain
	// mailbox.
	DetailInvalid = "invalid"

	// maxEmailRunes bounds a new address.
	maxEmailRunes = 254

	// emailTokenLife is how long a mail change link works.
	emailTokenLife = time.Hour

	messageWrongCurrent = "the current password is not correct"
	messageBusy         = "the server is busy, please try again shortly"
	messageTokenInvalid = "the link is not valid"

	// emailTokenBytes is the size of a mail change token, 256 bits.
	emailTokenBytes = 32

	// emailTokenDomain separates the hash of a mail change token from every
	// other token of this package, so a token of one kind cannot stand in
	// for another.
	emailTokenDomain = "govue/account/page/email-change/v1\x00"

	// emailRequestDomain separates the mail request key from the wrong
	// password key of [account.WrongPasswordKey].
	emailRequestDomain = "govue/account/page/email-request/v1\x00"

	// mailCeilingKey is the one key of the global ceiling. It is the key every
	// mail flow counts under, so a ceiling shared with another flow is one
	// counter.
	mailCeilingKey = mail.CeilingKey
)

// emailRequest is the body of [Handlers.Email].
type emailRequest struct {
	CurrentPassword string `json:"current_password"`
	NewEmail        string `json:"new_email"`
}

// emailAccepted is the one body of every 202 of [Handlers.Email].
type emailAccepted struct {
	Accepted bool `json:"accepted"`
}

// confirmRequest is the body of [Handlers.EmailConfirm].
type confirmRequest struct {
	Token string `json:"token"`
}

// emailMail is what the handler sends after it answered.
type emailMail int

const (
	mailNone emailMail = iota
	mailConfirm
	mailTaken
)

// hashEmailToken is the hash a token is stored under. Only this value is ever
// stored or looked up, never the token.
func hashEmailToken(token string) TokenHash {
	return hashWithDomain(emailTokenDomain, token)
}

// hashWithDomain is the SHA-256 of a domain separator and a token. Each kind
// of token has a domain of its own, so one kind cannot stand in for another.
func hashWithDomain(domain, token string) TokenHash {
	h := sha256.New()
	h.Write([]byte(domain))
	h.Write([]byte(token))

	var out TokenHash
	copy(out[:], h.Sum(nil))

	return out
}

// drawToken returns 256 random bits as base64url text.
func drawToken() (string, error) {
	raw := make([]byte, emailTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("page: read random bytes: %w", err)
	}

	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// newEmailToken returns a fresh token and its hash.
func newEmailToken() (token string, hash TokenHash, err error) {
	token, err = drawToken()
	if err != nil {
		return "", TokenHash{}, err
	}

	return token, hashEmailToken(token), nil
}

// mailRequestKey is the key of the mail request budget of an account: the hex
// SHA-256 of a domain separator and the id, so the limiter holds no raw id and
// the key never collides with [account.WrongPasswordKey].
func mailRequestKey(id string) string {
	sum := sha256.Sum256([]byte(emailRequestDomain + id))

	return hex.EncodeToString(sum[:])
}

// checkAddress returns a detail code, or "" for one plain ASCII mailbox that
// the mail package accepts as a recipient.
func checkAddress(s string) string {
	switch {
	case s == "":
		return DetailRequired
	case utf8.RuneCountInString(s) > maxEmailRunes:
		return DetailTooLong
	case !utf8.ValidString(s):
		return DetailInvalidChars
	}

	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return DetailInvalidChars
		}
	}

	for _, r := range s {
		if r > unicode.MaxASCII {
			return DetailNonASCII
		}
	}

	parsed, err := netmail.ParseAddress(s)
	if err != nil || parsed.Name != "" || parsed.Address != s {
		return DetailInvalid
	}

	if _, err := mail.Build(mail.Message{From: "probe@example.org", To: []string{s}, Subject: "x", Body: "x"}); err != nil {
		return DetailInvalid
	}

	return ""
}

// decode reads one JSON object into into: the content type has to be
// application/json, and api.DecodeLimit refuses a body over the limit, an
// unknown field and a second value.
func (h *Handlers) decode(r *http.Request, into any) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return api.New(http.StatusUnsupportedMediaType, api.CodeUnsupportedMediaType,
			"content type must be application/json")
	}

	return api.DecodeLimit(r, into, h.maxBodyBytes)
}

// busy is the 503 of a server without hashing capacity. Its message is chosen
// here and safe to send, hence Exposed.
func busy() error {
	err := api.Unavailable(messageBusy).Exposed()
	err.RetryAfter = account.HashingBusyRetryAfter

	return err
}

// checkPassword is the re-authentication of every action of the page: a peek of
// the wrong password budget, then the password. An account over its budget is
// refused before any derivation, so a thief gets no answer about the password
// and costs no hashing. A wrong password takes a token of the budget and
// answers 403, and nothing else ever does.
func (h *Handlers) checkPassword(ctx context.Context, id account.Identity, password string) error {
	budget := account.WrongPasswordKey(id.ID)
	if allowed, wait := h.limiter.Peek(budget); !allowed {
		return api.TooManyRequests(wait)
	}

	if err := h.accounts.VerifyPassword(ctx, id, password); err != nil {
		switch {
		case errors.Is(err, account.ErrInvalidCredentials):
			// The one place a token of the budget is spent. Take reports a
			// race lost to a concurrent attempt, and the refusal stands.
			_, _ = h.limiter.Take(budget)

			return api.New(http.StatusForbidden, account.CodeInvalidCredentials, messageWrongCurrent)
		case errors.Is(err, account.ErrHashingBusy):
			return busy()
		default:
			return api.Internal(fmt.Errorf("page: verify password: %w", err))
		}
	}

	return nil
}

// Email answers POST with the start of a mail change. The body holds
// current_password and new_email. The steps run in this order and stop at the
// first that refuses:
//
//  1. the method, the origin, a strict body and the session
//  2. a peek of the wrong password budget, 429 over budget
//  3. the password, where a wrong one spends a token of that budget and
//     answers 403 invalid_credentials
//  4. a token of the mail request budget of the account, 429 over budget
//  5. the address, 400 with the detail new_email
//  6. the limit of the mailbox, where a refusal answers the 202 and sends
//     nothing
//  7. the global ceiling, never refunded, 429 for every address alike
//  8. the token and its record, where a failure answers 500 and sends nothing
//  9. the 202, and then the mail
//
// The 202 and its body are equal for a free address, a taken one, the
// caller's own and a refused resend, so the answer says nothing about the
// address. A free address gets the confirmation mail with a link, a taken one
// the mail to a taken address, the caller's own and a refused resend none. A
// new request replaces the pending change of the account.
//
// The mail leaves in a goroutine after the answer. [Handlers.Wait] waits for
// it. Without the mail change the handler answers 404.
func (h *Handlers) Email() http.Handler {
	if !h.email {
		return api.NotFoundHandler()
	}

	return h.route(http.MethodPost, h.serveEmail)
}

func (h *Handlers) serveEmail(w http.ResponseWriter, r *http.Request) error {
	var req emailRequest
	if err := h.decode(r, &req); err != nil {
		return err
	}

	id, ok, err := h.current(r)
	if err != nil {
		return api.Unavailable("session store is unavailable").WithCause(err)
	}

	if !ok {
		return api.Unauthenticated("log in first")
	}

	ctx := r.Context()

	if err := h.checkPassword(ctx, id, req.CurrentPassword); err != nil {
		return err
	}

	if allowed, wait := h.limiter.Take(mailRequestKey(id.ID)); !allowed {
		return api.TooManyRequests(wait)
	}

	newLogin := h.normalize(req.NewEmail)
	if code := checkAddress(newLogin); code != "" {
		return api.Invalid("the new address is not valid").WithDetails(map[string]any{"new_email": code})
	}

	// A refused resend answers like an accepted request and sends nothing. The
	// ceiling below is not reached, so a mailbox cannot spend it.
	if allowed, _ := h.mailboxLimiter.Take(mail.MailboxKey(newLogin)); !allowed {
		return h.accepted(w)
	}

	// Never refunded, and the answer is the same for every address: the limit
	// is global, so it says nothing about this one.
	if allowed, wait := h.mailLimiter.Take(mailCeilingKey); !allowed {
		return api.TooManyRequests(wait)
	}

	kind, err := h.classify(ctx, id, newLogin)
	if err != nil {
		return err
	}

	token, hash, err := newEmailToken()
	if err != nil {
		return api.Internal(err)
	}

	if err := h.record(ctx, kind, hash, id, newLogin); err != nil {
		return err
	}

	// The answer first, then the mail, so the time of the SMTP server never
	// shows and the three cases look alike.
	answered := h.accepted(w)

	switch kind {
	case mailConfirm:
		link := h.confirmURL + "?token=" + token
		h.mailLater(r, "confirmation", newLogin, func() mail.Message { return h.texts.Confirm(newLogin, link) })
	case mailTaken:
		h.mailLater(r, "taken address", newLogin, func() mail.Message { return h.texts.Taken(newLogin) })
	case mailNone:
		// The caller's own address: nothing to confirm and nobody to warn.
	}

	return answered
}

// classify decides which mail the new address gets. The caller's own login is
// answered before the store is asked, since [Store.LoginTaken] counts every
// account, the caller's included.
func (h *Handlers) classify(ctx context.Context, id account.Identity, newLogin string) (emailMail, error) {
	if h.normalize(id.Login) == newLogin {
		return mailNone, nil
	}

	taken, err := h.store.LoginTaken(ctx, newLogin)
	if err != nil {
		return mailNone, api.Internal(fmt.Errorf("page: look up the new login: %w", err))
	}

	if taken {
		return mailTaken, nil
	}

	return mailConfirm, nil
}

// record stores the pending change of a free address. For every other case it
// drops the pending change of the account, so the newest request is the only
// one that has a working link and the store sees one write in each case.
func (h *Handlers) record(ctx context.Context, kind emailMail, hash TokenHash, id account.Identity, newLogin string) error {
	if kind != mailConfirm {
		if err := h.pending.Drop(ctx, id.ID); err != nil {
			return api.Internal(fmt.Errorf("page: drop the pending change: %w", err))
		}

		return nil
	}

	change := Change{
		AccountID: id.ID,
		OldLogin:  id.Login,
		NewLogin:  newLogin,
		Expires:   h.now().Add(emailTokenLife),
	}
	if err := h.pending.Put(ctx, hash, change); err != nil {
		return api.Internal(fmt.Errorf("page: store the pending change: %w", err))
	}

	return nil
}

// accepted writes the one 202 of the mail change.
func (h *Handlers) accepted(w http.ResponseWriter) error {
	return api.Write(w, http.StatusAccepted, emailAccepted{Accepted: true})
}

// EmailConfirm answers POST with the confirmation of a mail change. The body
// holds the token of the mail and nothing else. It needs no session, since the
// link is often opened on another device, and it keeps the origin check. It
// belongs outside the session bound CSRF middleware of the site, behind the
// site's per client limit.
//
// Every unknown, expired, used or conflicting token answers 400
// [CodeTokenInvalid]. The token is used up before the login is written, and a
// store failure on the write answers 500 without putting it back, so a retry
// needs a new request. A confirmation starts no session and sets no cookie. It
// answers an empty 200, and the old address gets the notice after the answer.
// Without the mail change the handler answers 404.
func (h *Handlers) EmailConfirm() http.Handler {
	if !h.email {
		return api.NotFoundHandler()
	}

	return h.route(http.MethodPost, h.serveConfirm)
}

func (h *Handlers) serveConfirm(w http.ResponseWriter, r *http.Request) error {
	var req confirmRequest
	if err := h.decode(r, &req); err != nil {
		return err
	}

	ctx := r.Context()
	now := h.now()

	change, err := h.pending.Take(ctx, hashEmailToken(req.Token), now)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return tokenInvalid()
		}

		return api.Internal(fmt.Errorf("page: take the pending change: %w", err))
	}

	// The record decides what is written: the account, the old and the new
	// login all come from it, and never from the request.
	if err := h.store.SetLogin(ctx, change.AccountID, change.OldLogin, change.NewLogin); err != nil {
		if errors.Is(err, ErrConflict) {
			return tokenInvalid()
		}

		return api.Internal(fmt.Errorf("page: set the login: %w", err))
	}

	h.notifyChanged(ctx, change)

	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)

	h.mailLater(r, "notice", change.OldLogin, func() mail.Message {
		return h.texts.Notice(change.OldLogin, change.NewLogin, now)
	})

	return nil
}

// notifyChanged runs [Config.Changed]. It gets no request and no writer, so
// it cannot start a session. A failure or a panic is logged by type and does
// not undo the change.
func (h *Handlers) notifyChanged(ctx context.Context, change Change) {
	if h.changed == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callbackTimeout)
	defer cancel()

	var err error

	cause := guard("changed callback", func() { err = h.changed(ctx, change.AccountID, change.NewLogin) })
	if cause == nil && err != nil {
		cause = typeCause("changed callback", err)
	}

	if cause != nil {
		h.log(ctx).ErrorContext(ctx, "page: mail change stands, the changed callback failed", "error", cause.Error())
	}
}

// tokenInvalid is the one refusal of a token, whatever the reason.
func tokenInvalid() error {
	return api.New(http.StatusBadRequest, CodeTokenInvalid, messageTokenInvalid)
}
