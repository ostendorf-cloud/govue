// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// MaxLoginLength is the most bytes a login may have, the longest address RFC
// 5321 allows. [Service.SignUp] refuses a longer one, and [Service.Login]
// treats a longer one as unknown without asking the store.
const MaxLoginLength = maxTOTPAccountName

// DefaultEndSessionsTimeout is how long [Service.ChangePassword] waits for
// the EndSessions callback when [ServiceConfig.EndSessionsTimeout] is zero.
const DefaultEndSessionsTimeout = 30 * time.Second

// MinEndSessionsTimeout is the shortest [ServiceConfig.EndSessionsTimeout]
// accepted.
const MinEndSessionsTimeout = time.Second

var (
	// ErrLoginInvalid is what [Service.SignUp] answers for a login that is
	// empty, longer than [MaxLoginLength], not valid UTF-8, not printable,
	// starts or ends with a space, or holds a colon, which the TOTP label
	// reserves. Whether a login must be an email address is the
	// application's check, before it calls SignUp.
	ErrLoginInvalid = errors.New("account: login is empty, too long, padded or not printable")

	// ErrSessionsNotEnded is what [Service.ChangePassword] answers, wrapping
	// the cause, when the new password is stored but the EndSessions
	// callback failed. The password change is known to have committed,
	// stands and is not rolled back. Sessions opened with the old password
	// may still be live, so the caller retries ending them and must not
	// tell the person the change failed. It is never returned when the
	// write itself failed.
	ErrSessionsNotEnded = errors.New("account: password changed, but ending the sessions failed")

	// ErrStale is what [Service.ChangePassword] answers when the stored
	// password hash changed between reading it and writing the new one, or
	// the account is gone. A concurrent password change does that, and so
	// does the rehash of a login with the same password that lands in
	// between, which rewrites the hash without changing the password.
	// Nothing was written and no session was ended. The caller asks the
	// person to try again. The current password may by then be another one.
	ErrStale = errors.New("account: the account changed during the call")
)

// ServiceConfig configures a [Service].
type ServiceConfig struct {
	// Store is the consumer's adapter. Required. It should pass the
	// accounttest suite.
	Store Store

	// Hasher hashes and verifies passwords. Required. Share one per process.
	Hasher *Hasher

	// Issuer is the application name an authenticator app groups the TOTP
	// entry under. Required, and a valid TOTP label: printable, no colon.
	Issuer string

	// EndSessions ends every session of the account with this id, in
	// whatever session store the application runs, for example with
	// session.Manager.EndAll and any device sessions as well.
	// [Service.ChangePassword] calls it after the new password is stored, and
	// [Service.EndSessions] calls it on request. Required: a password change that leaves the old sessions alive does
	// not lock out whoever knew the old password.
	EndSessions func(ctx context.Context, accountID string) error

	// EndSessionsTimeout bounds how long [Service.ChangePassword] waits for
	// EndSessions. Zero is [DefaultEndSessionsTimeout]. A value below
	// [MinEndSessionsTimeout], negative included, is refused: a timeout
	// that ends the callback before it can run turns every password change
	// into ErrSessionsNotEnded. A long one is accepted.
	EndSessionsTimeout time.Duration

	// Logger receives operational events, never a password, a hash, a
	// secret or a code. Required.
	Logger *slog.Logger

	// Now is the clock TOTP codes and pending logins are checked against.
	// Nil is time.Now.
	Now func() time.Time

	// Pending holds the pending logins of the two step login, between
	// [Service.LoginPassword] and a second step. Nil is a
	// [MemoryPendingStore] with its defaults and Now as its clock, which
	// holds a record on one replica only. A product with several replicas
	// sets a shared store.
	Pending PendingStore

	// HasPasskey reports whether the account with this id holds a passkey,
	// which [Service.LoginPassword] offers as a second step. Nil means no
	// account holds one. An error fails the password step and is never read
	// as no passkey.
	HasPasskey func(ctx context.Context, accountID string) (bool, error)

	// AllowPasswordOnly lets [Service.LoginPassword] sign in an account with
	// no usable second factor on its password alone. Off by default: such an
	// account then gets [ErrNoSecondFactor] and no session. An account with
	// an unconfirmed TOTP secret counts as one without a second factor. The
	// one shot [Service.Login] ignores it.
	AllowPasswordOnly bool

	// Recovery holds the hashed recovery codes behind
	// [Service.LoginRecovery] and [Service.ReplaceRecoveryCodes]. Nil means
	// the product offers no recovery codes: both answer
	// [ErrRecoveryNotConfigured], and there is no recovery route.
	Recovery RecoveryStore

	// OnRecoveryCodeUsed, when set, is called once for every recovery code
	// [Service.LoginRecovery] used up, so the product can tell the owner. It
	// gets the account and the codes left, -1 when counting them failed. It
	// runs after the sessions were ended or failed to end, and before
	// LoginRecovery returns. Its ctx is detached from the request's
	// cancellation and ends when the callback returns or after
	// EndSessionsTimeout, whichever comes first, so the callback must not
	// keep the ctx for work that outlives it. LoginRecovery waits for it at
	// most that long: a callback still running then keeps its goroutine until
	// it returns. A panic is recovered and logged by its Go type. It has
	// no way to stop the login.
	OnRecoveryCodeUsed func(ctx context.Context, id Identity, left int)
}

// Enrolment is what [Service.SignUp] hands back for the person to put into an
// authenticator app. It is returned once and never read back out of the
// store afterwards: a secret an API hands over again on request is not a
// second factor.
type Enrolment struct {
	// Secret is the base32 secret, for an app that cannot scan.
	Secret string

	// URI is the otpauth URI of the same secret, for a QR code.
	URI string
}

// Service is the local account logic: signup, TOTP confirmation, login and
// password change, on top of a [Store] and a [Hasher]. It holds no state of
// its own and is safe for concurrent use.
//
// A refused login or confirmation always answers [ErrInvalidCredentials],
// unwrapped, after one Argon2id derivation and one HMAC per step of the TOTP
// window. That holds for an unknown login, a disabled account, a wrong
// password, a wrong, missing or replayed code and an unconfirmed secret
// alike. The derivation runs at today's parameters when no usable hash
// exists: no account, no password, a corrupted hash. For an existing
// account with a valid hash it runs at the parameters stored in that hash,
// as [Hasher.VerifyPassword] says. After a parameter change, a wrong
// password for an account still on the old parameters therefore costs what
// those say, which can tell an outdated account from an unknown one by time
// until a login rehashes it. Today every hash both existing applications
// write uses today's parameters.
//
// Only an outcome nobody can reach without both factors differs in work:
// the conditional counter write runs after the password and the code
// matched, so its time tells nothing to whoever does not hold both already.
//
// The service does not normalise logins and never trims them. Letter case,
// Unicode composed and decomposed forms, confusable characters and
// surrounding spaces are the adapter's or the application's to handle,
// before SignUp and before Login, and the same way for both. An application
// whose handler trimmed the login before, as calbridge's login did, keeps
// trimming there, or a login typed with a leading space no longer finds its
// account. A login SignUp refuses as a label never reaches the store from
// Login or ConfirmTOTP and is refused like an unknown login.
type Service struct {
	store       Store
	hasher      *Hasher
	issuer      string
	endSessions func(ctx context.Context, accountID string) error
	endTimeout  time.Duration
	logger      *slog.Logger
	now         func() time.Time

	pending           PendingStore
	hasPasskey        func(ctx context.Context, accountID string) (bool, error)
	allowPasswordOnly bool

	recovery       RecoveryStore
	onRecoveryUsed func(ctx context.Context, id Identity, left int)

	// mac is hmacSHA1. Tests replace it to count the TOTP work.
	mac macFunc
}

// NewService validates cfg and returns a Service.
func NewService(cfg ServiceConfig) (*Service, error) {
	switch {
	case cfg.Store == nil:
		return nil, errors.New("account: service needs a store")
	case cfg.Hasher == nil:
		return nil, errors.New("account: service needs a hasher")
	case cfg.EndSessions == nil:
		return nil, errors.New("account: service needs an EndSessions callback")
	case cfg.Logger == nil:
		return nil, errors.New("account: service needs a logger")
	case !validLabel(cfg.Issuer, maxTOTPIssuer):
		return nil, fmt.Errorf("account: service issuer: %w", ErrTOTPLabelInvalid)
	case cfg.EndSessionsTimeout != 0 && cfg.EndSessionsTimeout < MinEndSessionsTimeout:
		return nil, fmt.Errorf("account: end sessions timeout %v is below %v", cfg.EndSessionsTimeout, MinEndSessionsTimeout)
	}

	now := cfg.Now
	if now == nil {
		now = time.Now
	}

	endTimeout := cfg.EndSessionsTimeout
	if endTimeout == 0 {
		endTimeout = DefaultEndSessionsTimeout
	}

	pending := cfg.Pending
	if pending == nil {
		memory, err := NewMemoryPendingStore(MemoryPendingConfig{Now: now})
		if err != nil {
			return nil, err
		}
		pending = memory
	}

	return &Service{
		store:             cfg.Store,
		hasher:            cfg.Hasher,
		issuer:            cfg.Issuer,
		endSessions:       cfg.EndSessions,
		endTimeout:        endTimeout,
		logger:            cfg.Logger,
		now:               now,
		pending:           pending,
		hasPasskey:        cfg.HasPasskey,
		allowPasswordOnly: cfg.AllowPasswordOnly,
		recovery:          cfg.Recovery,
		onRecoveryUsed:    cfg.OnRecoveryCodeUsed,
		mac:               hmacSHA1,
	}, nil
}

// CheckLogin reports whether login may be the login of a new account: it
// answers [ErrLoginInvalid] for the cases that error lists and nil otherwise.
// [Service.SignUp] runs it before any work, and a site that creates an account
// by another path, for example from a verified OIDC identity, runs it too, so
// both paths accept the same logins.
func CheckLogin(login string) error {
	if !validLabel(login, MaxLoginLength) || strings.TrimSpace(login) != login {
		return ErrLoginInvalid
	}

	return nil
}

// FoldLogin returns login with the ASCII letters A to Z in lower case and every
// other byte unchanged. It is the one case rule for a login that is a mail
// address: a store that treats two logins that differ only in case as one, and
// a site that derives a login from a verified address, both use it, so they
// cannot disagree. It is no Unicode folding on purpose. [strings.ToLower] and
// [strings.EqualFold] map a few non ASCII letters, among them U+212A KELVIN SIGN,
// onto ASCII letters, which would make two different addresses one login.
func FoldLogin(login string) string {
	b := []byte(login)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}

	return string(b)
}

// SignUp creates an account for login with password and a fresh TOTP secret,
// and returns its identity with the enrolment to show once. The secret is
// unconfirmed: the account cannot log in until [Service.ConfirmTOTP] has seen
// a code from it, so a person who never scanned the secret is not locked out
// by a signup that looked finished. No session is started here.
//
// A login that is already taken answers [ErrConflict]. With this flow an
// account existence oracle exists: anyone can learn whether an account
// exists by signing up with its login. Answering ErrConflict like a success
// in the handler does not hide it, since the next step tells: the confirm
// with the enrolment shown succeeds for a fresh login and is refused for a
// taken one. A product that must hide account existence has to defer
// creating the account until the person proved control of the address, for
// example through a mailed link, and SignUp does not support that. The work
// is the same either way, one derivation before the store is asked, so only
// the answers tell. Put the same per client rate limit in front of signup
// as in front of login.
//
// Other refusals are [ErrLoginInvalid], [ErrPasswordTooShort] and
// [ErrPasswordTooLong], checked before any hashing. [ErrHashingBusy] means
// nothing was created.
func (s *Service) SignUp(ctx context.Context, login, password string) (Identity, Enrolment, error) {
	if err := CheckLogin(login); err != nil {
		return Identity{}, Enrolment{}, err
	}
	if err := CheckPassword(password); err != nil {
		return Identity{}, Enrolment{}, err
	}

	secret, err := GenerateTOTPSecret()
	if err != nil {
		return Identity{}, Enrolment{}, err
	}

	// Built before the account exists, so nothing is left behind when it
	// fails. The login passed validLabel above, so a failure is a bug.
	uri, err := TOTPProvisioningURI(s.issuer, login, secret)
	if err != nil {
		return Identity{}, Enrolment{}, fmt.Errorf("account: build the totp provisioning uri: %w", err)
	}

	hash, err := s.hasher.HashPassword(ctx, password)
	if err != nil {
		return Identity{}, Enrolment{}, err
	}

	rec, err := s.store.Create(ctx, Record{Login: login, PasswordHash: hash, TOTPSecret: secret})
	if err != nil {
		if errors.Is(err, ErrConflict) {
			return Identity{}, Enrolment{}, ErrConflict
		}

		return Identity{}, Enrolment{}, fmt.Errorf("account: create account: %w", err)
	}

	return Identity{ID: rec.ID, Login: rec.Login}, Enrolment{Secret: secret, URI: uri}, nil
}

// ConfirmTOTP confirms the unconfirmed TOTP secret of the account behind
// login with a code from it, and returns the account's identity. No session
// exists before the first login, so the password gates it, as it gates a
// login. The code is consumed: [Store.ConfirmTOTP] stores its counter, so it
// cannot log in afterwards. The caller may start a session with the returned
// identity, since the call proved both factors.
//
// Every refusal answers [ErrInvalidCredentials] after the same work as a
// refused login, including an account whose secret is already confirmed. Of
// two confirmations racing with one code, the store lets exactly one pass.
func (s *Service) ConfirmTOTP(ctx context.Context, login, password, code string) (Identity, error) {
	a, err := s.authenticate(ctx, login, password, code)
	if err != nil {
		return Identity{}, err
	}

	if !a.ok || a.rec.TOTPCounter != 0 {
		return Identity{}, ErrInvalidCredentials
	}

	if err := s.store.ConfirmTOTP(ctx, a.rec.ID, a.rec.TOTPSecret, a.counter); err != nil {
		if errors.Is(err, ErrNotFound) {
			return Identity{}, ErrInvalidCredentials
		}

		return Identity{}, fmt.Errorf("account: confirm totp secret: %w", err)
	}

	return Identity{ID: a.rec.ID, Login: a.rec.Login}, nil
}

// Login checks login, password and a TOTP code together and returns the
// account's identity. There is no half logged in state between a password
// step and a code step.
//
// Every refusal answers [ErrInvalidCredentials], unwrapped, after the same
// work; see [Service]. A login that could not be decided is not a refusal:
// [ErrHashingBusy] when no derivation slot came free, and a wrapped store
// error when the store failed. Neither consumes the code.
//
// The code is consumed by [Store.AdvanceTOTPCounter], the only replay guard
// here. The service never compares the code's counter with one it read: of
// two logins racing with one code, the store's conditional write lets exactly
// one pass, and the other is refused.
//
// When the stored hash is outdated, a successful login rewrites it at today's
// parameters; see [PasswordCheck.NeedsRehash]. That is best effort: a failure
// is logged and the login still succeeds.
func (s *Service) Login(ctx context.Context, login, password, code string) (Identity, error) {
	a, err := s.authenticate(ctx, login, password, code)
	if err != nil {
		return Identity{}, err
	}

	// A secret is confirmed exactly when its counter is above zero. The
	// store refuses to advance an unconfirmed one as well, and this check
	// keeps the refusal here if an adapter misses it.
	if !a.ok || a.rec.TOTPCounter <= 0 {
		return Identity{}, ErrInvalidCredentials
	}

	if err := s.store.AdvanceTOTPCounter(ctx, a.rec.ID, a.counter); err != nil {
		if errors.Is(err, ErrNotFound) {
			return Identity{}, ErrInvalidCredentials
		}

		return Identity{}, fmt.Errorf("account: consume totp code: %w", err)
	}

	if a.needsRehash {
		// The one shot login binds nothing to the hash it leaves behind.
		_ = s.rehash(ctx, a.rec, password)
	}

	return Identity{ID: a.rec.ID, Login: a.rec.Login}, nil
}

// ChangePassword replaces the password of the account behind id, after
// checking current, and ends every session of the account.
//
// The order is fixed: the new hash is committed with [Store.SetPasswordHash]
// first, and only then EndSessions runs. Ending the sessions first would
// leave a window in which a session started with the old password, which
// still verifies, survives the change. EndSessions runs with ctx detached
// from its cancellation but keeping its values, so a client that hangs up
// after the commit does not keep its old sessions. It is bounded by
// [ServiceConfig.EndSessionsTimeout].
//
// The write is a compare and set on the hash the current password was
// verified against. Of two changes racing from the same password, exactly
// one wins.
//
// Once the current password is verified, the call has four outcomes, and
// the caller tells them apart like this:
//
//   - nil: the password changed and every session ended.
//   - [ErrSessionsNotEnded], wrapping the cause: the password changed, but
//     EndSessions failed or timed out. The change stands and is not rolled
//     back. The caller retries ending the sessions and must not tell the
//     person the change failed.
//   - [ErrStale]: the compare and set was refused, nothing changed, and no
//     session was ended, since whatever changed the hash ended them or kept
//     the password. The caller asks the person to try again.
//   - any other error, the store's error wrapped: whether the write
//     committed is not known, since a driver can commit and still report
//     the context ending. The sessions are ended anyway, since ending them
//     once too often is harmless. If that fails too, its error is joined in,
//     without ErrSessionsNotEnded, which would claim the password changed.
//     The caller tells the person the change may not have happened and to
//     log in with the new password to find out.
//
// The service never trims the login or the passwords. An application whose
// handler trimmed before, as calbridge's login did, keeps trimming in its
// handler, or a login with a leading space no longer finds its account.
//
// A new password that breaks the policy answers [ErrPasswordTooShort] or
// [ErrPasswordTooLong] before any hashing. A wrong current password, an
// account that is gone or disabled, or a login that now names another
// account answers [ErrInvalidCredentials]. The application starts a fresh
// session for the caller afterwards, if it wants one.
func (s *Service) ChangePassword(ctx context.Context, id Identity, current, next string) error {
	if err := CheckPassword(next); err != nil {
		return err
	}

	rec, found, err := s.lookup(ctx, id.Login)
	if err != nil {
		return err
	}
	if !found || rec.ID != id.ID {
		return ErrInvalidCredentials
	}

	check, err := s.hasher.VerifyPassword(ctx, rec.PasswordHash, current)
	if errors.Is(err, ErrHashingBusy) {
		return err
	}
	if !check.Match {
		return ErrInvalidCredentials
	}

	hash, err := s.hasher.HashPassword(ctx, next)
	if err != nil {
		return err
	}

	// Written only over the hash the current password was verified against.
	// A concurrent change got there first when that fails, and it stands.
	err = s.store.SetPasswordHash(ctx, rec.ID, rec.PasswordHash, hash)
	switch {
	case err == nil:
	case errors.Is(err, ErrNotFound):
		return ErrStale
	default:
		// The write may have committed anyway: a driver can commit and
		// still report the context ending. Ending the sessions once too
		// often is harmless. A changed password with the old sessions
		// alive is not.
		// ErrSessionsNotEnded is left out on purpose: it says the password
		// changed, which is not known here.
		storeErr := fmt.Errorf("account: store the new password hash: %w", err)
		if endErr := s.endAllSessions(ctx, rec.ID); endErr != nil {
			return errors.Join(storeErr, fmt.Errorf("account: end sessions: %w", endErr))
		}

		return storeErr
	}

	if err := s.endAllSessions(ctx, rec.ID); err != nil {
		return fmt.Errorf("%w: %w", ErrSessionsNotEnded, err)
	}

	return nil
}

// VerifyPassword checks password against the stored hash of the account
// behind id, for a step that needs the password again while a session exists,
// such as a mail change or an account deletion. It returns nil when the
// account still exists under id.Login with id.ID and the password matches.
//
// Every refusal answers [ErrInvalidCredentials], unwrapped, after one Argon2id
// derivation: an unknown login, an identity of another account, an account
// without a password, a corrupted hash and a wrong password cost the same.
// [ErrHashingBusy] and a wrapped store error mean nothing was decided and stay
// their own errors. No TOTP code is involved: the session proved the second
// factor. The caller limits the wrong answers, see [WrongPasswordKey].
func (s *Service) VerifyPassword(ctx context.Context, id Identity, password string) error {
	rec, found, err := s.lookup(ctx, id.Login)
	if err != nil {
		return err
	}

	// rec is the zero Record when nothing was found, so the derivation runs
	// against an empty hash and costs what a real check costs.
	check, err := s.hasher.VerifyPassword(ctx, rec.PasswordHash, password)
	if errors.Is(err, ErrHashingBusy) {
		return err
	}

	if !found || rec.ID != id.ID || !check.Match {
		return ErrInvalidCredentials
	}

	return nil
}

// HasPassword reports whether the account behind id has a password, which
// means its stored hash is not empty. An account that signed up with a
// provider only may have none. An unknown login, or an identity whose id is
// not the account's, reports false. A store failure is returned wrapped.
// Nothing is derived, so it is cheap.
func (s *Service) HasPassword(ctx context.Context, id Identity) (bool, error) {
	rec, found, err := s.lookup(ctx, id.Login)
	if err != nil {
		return false, err
	}

	return found && rec.ID == id.ID && rec.PasswordHash != "", nil
}

// EndSessions ends every session of the account with this id through the
// [ServiceConfig.EndSessions] callback, for a step outside a password change
// that must end them, such as the revocation of an account deletion. The
// callback runs with ctx detached from its cancellation, so a client that
// hangs up does not stop it, and bounded by
// [ServiceConfig.EndSessionsTimeout].
//
// It returns the callback's error as it is, never [ErrSessionsNotEnded], which
// belongs to a password change that committed.
func (s *Service) EndSessions(ctx context.Context, id string) error {
	return s.endAllSessions(ctx, id)
}

// endAllSessions calls EndSessions with ctx detached from its cancellation,
// so its values stay and a client that hangs up does not stop it, and bounded
// by the configured timeout, so a hung callback cannot hold the call
// forever. It returns the callback's error as it is: whether that means
// ErrSessionsNotEnded depends on whether the write is known to have
// succeeded, which only the caller knows.
func (s *Service) endAllSessions(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.endTimeout)
	defer cancel()

	return s.endSessions(ctx, id)
}

// attempt is the outcome of authenticate.
type attempt struct {
	rec         Record
	counter     int64
	ok          bool
	needsRehash bool
}

// authenticate looks login up and checks password and code against it. The
// work is the same whatever it finds: one derivation, against an empty hash
// for no account, and one HMAC per step of the window, against an empty
// secret for no account. ok reports that an account was found and both
// factors matched. It says nothing about the account's TOTP state, which the
// caller checks. An error means nothing was decided.
func (s *Service) authenticate(ctx context.Context, login, password, code string) (attempt, error) {
	rec, found, check, err := s.checkPassword(ctx, login, password)
	if err != nil {
		return attempt{}, err
	}

	// rec is the zero Record when nothing was found, so the code check runs
	// against an empty secret and costs what a real check costs.
	counter, codeOK := verifyTOTPCode(s.mac, rec.TOTPSecret, code, s.now())

	return attempt{
		rec:         rec,
		counter:     counter,
		ok:          found && check.Match && codeOK,
		needsRehash: check.NeedsRehash,
	}, nil
}

// checkPassword looks login up and checks password against it, with one
// derivation whatever it finds: against an empty hash for no account. found
// reports that an account was found, and check.Match only matters with it.
// An error means nothing was decided.
func (s *Service) checkPassword(ctx context.Context, login, password string) (Record, bool, PasswordCheck, error) {
	rec, found, err := s.lookup(ctx, login)
	if err != nil {
		return Record{}, false, PasswordCheck{}, err
	}

	// rec is the zero Record when nothing was found, so the check runs
	// against an empty hash and costs what a real check costs.
	check, err := s.hasher.VerifyPassword(ctx, rec.PasswordHash, password)
	switch {
	case errors.Is(err, ErrHashingBusy):
		return Record{}, false, PasswordCheck{}, err
	case errors.Is(err, ErrPasswordHashInvalid):
		// Debug, not a warning: anyone can reach this path without
		// credentials, once per request, and must not flood the log.
		s.logger.LogAttrs(ctx, slog.LevelDebug, "account: stored password hash is not a valid argon2id hash",
			slog.String("account_id", rec.ID))
	}

	return rec, found, check, nil
}

// lookup finds the account behind login. No account is not an error. A login
// SignUp would refuse as a label, empty, longer than MaxLoginLength, not
// valid UTF-8, not printable or holding a colon, is treated as unknown and
// never sent to the store. A store may answer such a value with an error of
// its own, a NUL byte in a Postgres text column does, which would turn a
// refusal into a store failure without the equal work.
func (s *Service) lookup(ctx context.Context, login string) (Record, bool, error) {
	if !validLabel(login, MaxLoginLength) {
		return Record{}, false, nil
	}

	rec, err := s.store.FindByLogin(ctx, login)
	switch {
	case err == nil:
		return rec, true, nil
	case errors.Is(err, ErrNotFound):
		return Record{}, false, nil
	default:
		return Record{}, false, fmt.Errorf("account: look up account: %w", err)
	}
}

// rehash rewrites the outdated hash of rec with password at today's
// parameters. It is best effort and logs a failure without any secret.
//
// The write is a compare and set on the hash the login just verified. A
// password change landing between the login's lookup and this write moves
// the hash, the write is refused, and the change stands. The rehash is then
// dropped, logged at debug level only, since nothing went wrong.
//
// It returns the hash the store holds afterwards as far as the call knows: the
// new one after a successful write, the old one otherwise.
func (s *Service) rehash(ctx context.Context, rec Record, password string) string {
	hash, err := s.hasher.HashPassword(ctx, password)
	if err != nil {
		// A password below today's policy, kept by an adopted account,
		// lands here too. The old hash stays and still verifies.
		s.logger.LogAttrs(ctx, slog.LevelWarn, "account: rehash password: hashing failed, kept the old hash",
			slog.String("account_id", rec.ID), slog.Any("error", err))

		return rec.PasswordHash
	}

	err = s.store.SetPasswordHash(ctx, rec.ID, rec.PasswordHash, hash)
	switch {
	case err == nil:
		return hash
	case errors.Is(err, ErrNotFound):
		s.logger.LogAttrs(ctx, slog.LevelDebug, "account: rehash password: the hash changed meanwhile, dropped",
			slog.String("account_id", rec.ID))
	default:
		s.logger.LogAttrs(ctx, slog.LevelWarn, "account: rehash password: store write failed, kept the old hash",
			slog.String("account_id", rec.ID), slog.Any("error", err))
	}

	return rec.PasswordHash
}
