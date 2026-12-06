// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import type { ApiClient } from './client'

/**
 * The answers of the Go account package's handlers. The server may add fields
 * in a later release, a token for a native app among them, so a client reads
 * the names it knows and ignores the rest. That is what the index signature
 * says.
 */

/** The 200 answer of the login and the TOTP confirm handlers. */
export interface LoginResult {
  login: string
  [field: string]: unknown
}

/**
 * A registered passkey as the passkey handlers list it. The id is base64url,
 * the times are RFC 3339, and `last_used_at` is null before the first login.
 */
export interface Passkey {
  id: string
  name: string
  created_at: string
  last_used_at: string | null
  [field: string]: unknown
}

/**
 * The 200 answer of `GET info` of the Go account/page package. A flag that is
 * off or missing means the control is not shown. `has_password` is false for
 * an account without a password hash, which sees no control that needs one.
 */
export interface AccountInfo {
  login: string
  /** The password form is on. */
  password: boolean
  has_password: boolean
  /** The mail change is on. */
  email: boolean
  /** The account deletion is on. */
  delete: boolean
  oidc: {
    enabled: boolean
    linked: boolean
    providers?: OidcProvider[]
    /** The site turned the identity list and the unlink on. */
    unlink?: boolean
    identities?: OidcIdentity[]
  }
  [field: string]: unknown
}

/**
 * One linked identity of the account, as `oidc.identities` of the info answer
 * names it. `id` is an opaque handle that `POST oidc/unlink` takes, it says
 * nothing about the identity. `provider` and `label` name the provider and
 * are empty when the site no longer has it. The issuer, the subject and the
 * mail address of the identity never reach the page.
 */
export interface OidcIdentity {
  id: string
  provider?: string
  label?: string
}

/**
 * One identity provider of the link, as `oidc.providers` of the info answer
 * names it. `name` is what `POST oidc/link` takes as `provider`, `label` is
 * the text of the button. A site with a single provider sends no list.
 */
export interface OidcProvider {
  name: string
  label: string
}

/** The 200 answer of the password change. The change stands in both cases. */
export interface PasswordChangeResult {
  password_changed: boolean
  /** False when ending the sessions failed after the commit. */
  sessions_ended: boolean
  [field: string]: unknown
}

/** The answer of `POST oidc/link`: where the browser goes to link. */
export interface OidcLinkResult {
  redirect: string
  [field: string]: unknown
}

/** The 200 answer of `POST delete`: the deletion is queued. */
export interface DeleteResult {
  /** RFC 3339, the time the account is removed unless the person revokes. */
  due: string
  sessions_ended: boolean
  [field: string]: unknown
}

/** The 200 answer of `POST delete/revoke`. */
export interface RevokeResult {
  sessions_ended: boolean
  [field: string]: unknown
}

/** The TOTP enrolment a signup answers with, once. */
export interface Enrolment {
  /** The base32 secret, for an app that cannot scan. */
  secret: string
  /** The otpauth URI of the same secret. */
  uri: string
}

/** The 201 answer of the signup handler. */
export interface SignupResult {
  login: string
  enrolment: Enrolment
  [field: string]: unknown
}

/**
 * The 200 answer of the password step of the two step login. With
 * `second_step` false the password alone signed in, which only a site that
 * allows it gets, and `login` is set. With `second_step` true no session
 * exists yet: the server set the pending login cookie and `totp` and
 * `passkey` name the second steps on offer.
 */
export interface PasswordStepResult {
  login?: string
  second_step: boolean
  totp: boolean
  passkey: boolean
  [field: string]: unknown
}

/**
 * The 200 answer of the recovery code step. `recovery_codes_left` counts the
 * codes the account holds after this one, so a page can ask for a new set, and
 * is -1 when the server could not count them.
 */
export interface RecoveryLoginResult extends LoginResult {
  recovery_codes_left: number
}

/** The 200 answer of `POST recovery-codes`: the new set, shown once. */
export interface RecoveryCodesResult {
  codes: string[]
  [field: string]: unknown
}

/** The code of a right password of an account with no usable second factor. */
export const NO_SECOND_FACTOR = 'no_second_factor'

/** The password step. The pending cookie is the server's to set and to read. */
export function postPasswordStep(
  client: ApiClient,
  prefix: string,
  body: { login: string; password: string },
): Promise<PasswordStepResult> {
  // A 401 is the answer to a wrong guess here, not a lost session.
  return client.post<PasswordStepResult>(`${prefix}/password`, body, {
    skipUnauthenticatedHook: true,
  })
}

/**
 * A second step with a code. The code goes in the body and nowhere else: the
 * pending login is in a cookie the page cannot read.
 */
export function postSecondStep<T extends LoginResult>(
  client: ApiClient,
  prefix: string,
  step: 'totp' | 'recovery',
  code: string,
): Promise<T> {
  return client.post<T>(`${prefix}/${step}`, { code }, { skipUnauthenticatedHook: true })
}

/** A new set of recovery codes, gated on the password of a signed in account. */
export function postRecoveryCodes(
  client: ApiClient,
  path: string,
  password: string,
): Promise<RecoveryCodesResult> {
  return client.post<RecoveryCodesResult>(path, { password })
}
