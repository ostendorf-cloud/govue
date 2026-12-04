// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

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
