// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

// Package account gives an application local accounts with a password and a
// TOTP second factor, against the application's own tables.
//
// This package owns no schema. Applications already differ in how they store
// an account, so a consumer satisfies [Store] with an adapter over what it has.
// Adopting this package is an adapter, not a data migration.
//
// The package holds the contract, [Identity], [Store], [Record] and the
// errors, the two checks a login is built from, Argon2id password hashing in
// [Hasher] and TOTP in [VerifyTOTPCode], and [Service], which combines them
// with the store: signup, TOTP confirmation, login and password change.
// [Handlers] puts JSON over HTTP on top of the service.
//
// The accounttest package holds the conformance suite every adapter runs
// against its own storage, and an in memory store for tests.
//
// # The service
//
// [Service.SignUp] creates an account with an unconfirmed TOTP secret.
// [Service.ConfirmTOTP] confirms it with a code, gated on the password,
// since no session exists yet. Only then can [Service.Login] succeed, which
// checks the password and the code in one call. [Service.ChangePassword]
// stores the new hash first and then calls the application's EndSessions
// callback, in that order. The package imports nothing from session.
//
// [Store.SetPasswordHash] is a compare and set on the hash the caller read.
// Of two password changes racing from one password exactly one wins, and the
// other answers [ErrStale]. A rehash after a login never puts back a password
// that was changed meanwhile.
//
// SignUp answers [ErrConflict] for a taken login. With this flow an account
// existence oracle exists, and an application cannot hide it by faking a
// success, since the confirm step tells again. A product that must hide it
// defers account creation until the person proved control of the address,
// which SignUp does not support. See [Service.SignUp].
//
// The service does not normalise logins: letter case, Unicode forms and
// confusable characters are the adapter's or the application's job.
//
// # HTTP handlers
//
// [NewHandlers] returns [Handlers] with one http.Handler per step: Signup,
// ConfirmTOTP, Login, ChangePassword and Logout. A product mounts the ones
// it offers, each on a POST route. A product without open registration
// mounts no signup handler, and [HandlerConfig.AllowSignup] decides per
// request where registration is open but conditional.
//
// Like the oidc handlers they take callbacks, so this package imports nothing
// from session: [HandlerConfig.StartSession] turns a verified [Identity] into
// a session, [HandlerConfig.EndSession] ends the one session of a logout,
// [HandlerConfig.CurrentIdentity] reads the account of a request, and the
// service's EndSessions callback ends every session after a password change.
//
// Requests and answers are JSON objects with named fields, never a bare
// value: [SignupRequest], [CredentialsRequest] and [PasswordChangeRequest] in,
// [SignupResult], [LoginResult] and [PasswordChangeResult] out, errors in the
// shape of the api package. Fields may be added to an answer in a later
// release, for a token a native app can use instead of a cookie, so a client
// reads the names it knows and ignores the rest. A request never takes a
// field this package does not name.
//
// Every handler checks, in this order, the method (POST only), the origin
// with net/http.CrossOriginProtection, and the body. A request with a
// Sec-Fetch-Site of cross-site or same-site, or an Origin other than this host
// or [HandlerConfig.TrustedOrigins], is refused with 403, with or without a
// session. A request that carries neither header passes, as it does for the
// csrf package: that is every client that is not a browser. The session bound
// CSRF token stays the application's middleware, as for any unsafe route.
// The body has to be application/json, at most [DefaultMaxBodyBytes] unless
// configured, one object, with no unknown field.
//
// A refused login, and a refused TOTP confirmation, answer 401 with
// [CodeInvalidCredentials] and one message, whether the login is unknown, the
// password or the code wrong or replayed, the secret unconfirmed or the
// account disabled. A server without capacity to hash answers 503 with
// Retry-After instead, which says nothing about the guess. Neither the
// password, a code, a secret nor a hash reaches the log or an answer, and no
// session is started on any failure.
//
// Four routes need a per client rate limit in front of them: signup, login,
// TOTP confirmation and password change. Each costs an Argon2id derivation and
// the hasher has one slot by default, so without a limit anyone keeps it busy
// and everybody gets 503. Confirmation needs no session. Password change
// answers 403 for a wrong current password and 200 for the right one, so a
// stolen session can test passwords as fast as the hasher allows. Signup
// answers 409 for a taken login and so is an account existence oracle. See
// [Service.SignUp].
//
// A login does not end a session the request already carries. The
// application ends it in StartSession before it starts the new one.
//
// Bodies are decoded by Go's encoding/json with unknown fields refused. Field
// names match case insensitively, of two equal keys the last wins, and invalid
// UTF-8 is replaced by U+FFFD. A proxy or a WAF that parses JSON differently
// is out of scope. For the same reason AllowSignup, which runs before the body
// is read, cannot take an invite code from it: an invite check reads a header,
// a cookie or a query parameter.
//
// The ids of local accounts and the subjects of an OIDC login share the
// namespace of the session's subject, which EndAll keys on. A product that runs
// both prefixes one of them, for example "local:" before the account id, or an
// OIDC subject could end up equal to a local id and share its sessions.
//
// A password change answers with the four outcomes of
// [Service.ChangePassword]: 200 with sessions_ended true, 200 with
// sessions_ended false when the change stands but ending the sessions failed,
// 409 [CodeStale] when nothing changed, and 500 [CodePasswordChangeUnknown]
// when the change may not have happened. Every session of the account ends
// with it, the caller's own included, and the handler starts none.
//
// # Steps behind a session
//
// A page behind a session, such as an account page, needs the password again
// for a sensitive step. [Service.VerifyPassword] checks it for an [Identity]
// after one Argon2id derivation, also for an unknown account, and answers
// [ErrInvalidCredentials] for every refusal. [ErrHashingBusy] and a store
// failure stay their own errors. [Service.HasPassword] says whether the
// account has a password at all. [Service.EndSessions] runs the EndSessions
// callback with its timeout and returns its error as it is, never
// [ErrSessionsNotEnded].
//
// These checks tell a right password from a wrong one, so they need a budget
// per account, which the client address alone cannot give. [WrongPasswordKey]
// is the key of that budget in a [ratelimit.Limiter], the hex SHA-256 of a
// domain separator and the account id. [HandlerConfig.AccountLimiter] applies
// it to the password change: the handler peeks the key before it derives,
// answers 429 with Retry-After when the account is over its budget and takes
// a token only after a wrong password. A right password spends nothing. Nil
// means no per account limit. A page that checks the same password in other
// routes uses the same limiter and key, so all of them share one budget.
//
// # The two step login
//
// Next to the one shot [Service.Login] the package offers a login in two
// steps, the spec of which is the ADR on the two step login. [Service.LoginPassword]
// checks the password alone. For an account with a usable second factor it
// starts no session and returns a token in [PasswordStep.Pending]. The
// [PendingLogin] behind it lives for [PendingLifetime] in the [PendingStore]
// of [ServiceConfig.Pending], an in memory store by default, and allows
// [PendingAttempts] wrong second steps. [Service.LoginTOTP] and
// [Service.LoginRecovery] finish it with a code, and a passkey finishes it
// through the passkey package. A pending login is bound to the account and to
// the hash of the password it was made with, so a password change ends it. A
// token works once: a wrong code puts the record back under a fresh token with
// one attempt fewer and the same expiry.
//
// An account with no usable second factor gets [ErrNoSecondFactor] and no
// session, unless [ServiceConfig.AllowPasswordOnly] signs it in on its
// password. An unconfirmed TOTP secret counts as no second factor, and
// [ServiceConfig.HasPasskey] tells the service about passkeys.
//
// Recovery codes are the way back for a lost device. [ServiceConfig.Recovery]
// sets the [RecoveryStore], and without it there are no recovery codes and no
// recovery route. [Service.ReplaceRecoveryCodes] makes a set of
// [RecoveryCodeCount] codes of 16 base32 characters, shown once, gated on the
// password. Only hashes are stored, and a new set replaces the old one.
// [Service.LoginRecovery] uses one code up, ends every session of the account
// and reports the codes left. Each use is logged at Warn and calls
// [ServiceConfig.OnRecoveryCodeUsed].
//
// The handlers are [Handlers.LoginPassword], [Handlers.LoginTOTP],
// [Handlers.LoginRecovery] and [Handlers.ReplaceRecoveryCodes], with the
// bodies [PasswordLoginRequest], [SecondStepRequest] and
// [RecoveryCodesRequest] and the answers [PasswordStepResult],
// [RecoveryLoginResult] and [RecoveryCodesResult]. The pending token travels
// in a cookie, [PendingCookieName], never in a body. It is HttpOnly and
// SameSite=Strict, and carries the __Host- prefix. [HandlerConfig.AllowPlainHTTP] drops
// the prefix and the Secure attribute, [PlainPendingCookieName], for
// development on a loopback address, and is never set in production.
// A right password of an account with no second factor answers 403
// [CodeNoSecondFactor]. Every refused second step answers the one 401 of a
// failed login. The routes need a per client rate limit like the one shot
// login, and the wrong codes of the TOTP and the recovery step share one
// budget per account, [SecondFactorKey], on [HandlerConfig.AccountLimiter].
//
// The passkey package finishes a pending login without reading the cookie
// itself. [Handlers.HoldPendingLogin] checks the pending login and puts it
// back under a fresh token, and returns the account id and a reference to
// that token. [Handlers.FinishPendingLogin] takes the pending login behind the
// reference, runs the passkey check as a callback and returns the [Identity],
// leaving the session to the caller. A failed check costs an attempt like a
// wrong TOTP code. Neither of the two touches the budget of [SecondFactorKey].
// None of the two step handlers reads or sets the known device cookie.
//
// # Known devices
//
// An application often caps all attempts at one login, from any client, to
// protect the second factor after a password leaked. A distributed attacker
// can hold that per login ceiling dry and then the owner is refused too, with
// the right password and code. [KnownDevices] lets a browser that signed in
// before skip the ceiling. It is off unless [HandlerConfig.KnownDevices] and
// [HandlerConfig.Ceiling] are both set, and then the signup, confirmation and
// login handlers call the ceiling themselves, after the body is read, for
// every request that is not from a known device. The strict per client and
// per login and client limits stay in front of the route as before.
//
// What a known device gains is the skip of the ceiling only. The password and
// the TOTP code are still checked and the other limits still count.
//
// A successful login or confirmation sets the cookie. A logout clears it.
// A password change makes every cookie of the account invalid, because the
// HMAC covers the password hash, with no store method and no list on the
// server. The response to a successful change that ended every session sets
// a fresh cookie bound to the new hash, so the device that changed the
// password stays known and every other copy stays unknown. When the sessions
// could not be ended, that response clears the cookie instead. There is no
// way to revoke one device. Rotating the key revokes all.
//
// The cookie is SameSite=Lax and has no Domain, so a browser sends it with
// requests to the host that set it. A frontend on another origin of the same
// site, such as a sibling subdomain listed in the trusted origins, sends it
// when its requests include credentials. A frontend on another site does not
// send it, and gets no skip.
//
// What a privacy text can say about the cookie (a consumer quotes and adapts
// this): after a successful sign in the site stores one cookie on the device,
// named __Host-govue_device. It holds a random device number, an expiry time
// and a cryptographic signature, and no name, email address or other personal
// data. It is strictly necessary for the sign in's protection against
// guessing: it lets this device sign in while the account is under attack. It
// is HttpOnly, sent to this site only, and lasts 90 days from the last sign
// in, unless the site sets another [KnownDevicesConfig.Lifetime]. Signing out
// deletes it, and changing the password replaces it. It is never used for tracking and
// never sent to a third party.
//
// # Password hashing
//
// [Hasher] writes Argon2id in the PHC string format and reads the parameters
// of a stored hash back from it, so a later parameter change keeps older
// hashes verifiable and [PasswordCheck.NeedsRehash] says when to rewrite one.
// Every [Hasher.VerifyPassword] call runs one derivation, also for an unknown
// account, which passes the empty string.
//
// The cap on concurrent derivations is global to the Hasher: one slot by
// default, [HasherConfig.MaxConcurrentHashes], with a wait of
// [DefaultHashWait]. Sustained login traffic from anyone answers
// [ErrHashingBusy] for everyone. Put a per client rate limit in front of the
// login route, as the example application does with the ratelimit package
// and middleware.NewRateLimit.
//
// # TOTP
//
// [VerifyTOTPCode] accepts one step either side of now and returns the
// counter of the matched step, the highest if a code matches two. The caller
// consumes it with [Store.AdvanceTOTPCounter], and only that conditional
// write refuses a replayed code.
//
// # One identity, whatever the path
//
// [Identity] is what every login path converges on. Its ID is the consumer's
// own account id, opaque here and never a provider's subject claim, so a
// session keys on one identifier however the login happened. A passkey login,
// added by a separate package, yields the same Identity as a password and
// TOTP login.
//
// # The store exposes only what the logic calls
//
// [Store] has the six methods the logic needs for login, TOTP enrolment and
// password change, and nothing else. There is no method for a provider
// identity, a connected account or a tenant, so no code here can reach one.
// That makes the boundary structural rather than a check somebody could
// forget. See the [Store] doc comment before adding a method.
//
// # Replay is refused in the store
//
// A TOTP code is good once. [Store.AdvanceTOTPCounter] is a conditional write:
// the store compares and writes in one statement and answers [ErrNotFound]
// when the counter did not move. Of two logins racing with the same code,
// exactly one passes.
//
// # One answer for every failed login
//
// Every refused login answers [ErrInvalidCredentials], whatever was wrong, so
// the answer never tells which part of a guess was right. It also costs one
// Argon2id derivation and the same HMACs, against empty values when no
// account matched. The derivation runs at today's parameters without a
// usable hash and at the stored parameters for an existing account with a
// password, so after a parameter change an account still on the old
// parameters costs what those say until a login rehashes it.
package account
