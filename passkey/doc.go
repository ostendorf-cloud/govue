// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

// Package passkey gives an account of the account package passkeys: WebAuthn
// credentials a person registers while logged in and then logs in with,
// next to the password and TOTP login and never instead of it.
//
// This package owns no schema. A consumer satisfies [Store] with an adapter
// over its own tables, and the passkeytest package holds the conformance
// suite every adapter runs and an in memory store.
//
// # Relying party
//
// [Config.RPID] is required configuration and never derived from a request's
// Host header. Startup refuses an RP id that is not the host or a parent of
// the host of every one of [Config.Origins], and an origin that is not https,
// with http allowed on localhost only. The RP id cannot change later: every
// passkey is bound to it, so a change loses all of them.
//
// # Challenges
//
// A challenge is single use. The begin handlers store it in a
// [ChallengeStore] under a random id and send that id in an HttpOnly cookie.
// The finish handlers take it, which deletes it in the same step, whatever
// the outcome. A registration challenge is bound to the account that began
// it, a login challenge to the browser that holds the cookie, and a second
// factor challenge to the account of the pending login it began for. No
// ceremony finishes another. [MemoryChallengeStore] is the bounded default
// for one process.
//
// A new begin replaces the cookie, so a browser runs one ceremony at a time.
// The finish of an older, overlapping ceremony takes the newer challenge,
// fails and clears the cookie, so both get the one refusal.
//
// # Handlers
//
// [Handlers.RegisterBegin], [Handlers.RegisterFinish], [Handlers.LoginBegin]
// and [Handlers.LoginFinish] run the ceremonies, [Handlers.List] and
// [Handlers.Delete] manage the passkeys of the logged in account.
// [Handlers.SecondFactorBegin] and [Handlers.SecondFactorFinish] finish a
// pending two step login with a passkey of its account, through
// [Config.SecondStep], and answer 404 without it. They answer
// JSON in the shape of the api package and check the method and the origin
// themselves, like the account handlers. Every refused login answers 401
// with account.CodeInvalidCredentials and one body. Rate limiting is the
// product's job: the begin and finish routes need a per client limit.
//
// Passkeys work with the cookie client only. The challenge cookie is host
// only and SameSite=Strict, and a login finish starts the application's
// session through StartSession.
//
// # The passkey second step
//
// [SecondStep] is the one way this package reaches a pending login of the
// two step login. [account.Handlers] implements it with
// [account.Handlers.HoldPendingLogin] and
// [account.Handlers.FinishPendingLogin]. The begin handler holds the pending
// login: it checks it, puts it back under a fresh token, sets the pending
// cookie to that token and keeps the reference to it, never the token, in the
// challenge on the server. The finish handler reads no pending cookie. It
// takes the pending login from the reference in the challenge, so a cookie
// swapped between begin and finish changes nothing. A failed assertion costs
// one attempt of the pending login like a wrong TOTP code, and a passed one
// uses it up and starts the session through StartSession.
//
// The passkey step neither peeks nor takes the budget of
// account.SecondFactorKey, and it has no known device memory: it does not
// read or set the known device cookie of account.KnownDevices.
//
// # Accounts
//
// The package imports account for [account.Identity], the code and error of a
// refused login and the [SecondStep] contract it checks against
// [account.Handlers]. A passkey login hands the application the same Identity a password and TOTP login does,
// through a StartSession callback with the signature of
// account.HandlerConfig.StartSession, so the application passes one function
// to both. account does not import this package, so an application without
// passkeys does not pull in the WebAuthn library. Like account, this package
// imports nothing from session.
//
// The user handle stored on the authenticator is 32 random bytes per
// account, not the account id. See [Credential].
//
// Deleting the last passkey of an account is refused when
// [Config.OtherFactors] reports no other way to log in. Recovery codes belong
// to the account package, and the product decides whether OtherFactors counts
// them. Without recovery codes, an account that loses its TOTP device and
// every passkey is locked out.
package passkey
