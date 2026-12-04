// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { ApiError, ErrorCode } from '../api/errors'
import type { NamedValues } from '../i18n/plugin'
import { MIN_PASSWORD_LENGTH } from './accountForm'
import { formatWait } from './contactForm'

type Translate = (key: string, named?: NamedValues) => string

/**
 * The codes of the account page routes, each with the catalogue key of its
 * text. account.CodeInvalidCredentials, account.CodeStale and
 * account.CodePasswordChangeUnknown of the Go account package, the
 * `token_invalid` of the two routes without a session, and the codes of the
 * api package and of this client that the page routes also answer with.
 * The server's own message is never shown: the code decides the text.
 */
export const ACCOUNT_PAGE_CODES = {
  invalid_credentials: 'govue.account.error.wrongPassword',
  token_invalid: 'govue.account.error.tokenInvalid',
  stale: 'govue.account.error.stale',
  password_change_unknown: 'govue.account.error.passwordUnknown',
  unauthenticated: 'govue.account.error.sessionEnded',
  unavailable: 'govue.account.error.busy',
  too_many_requests: 'govue.account.error.rateLimited',
  network: 'govue.account.error.network',
  timeout: 'govue.account.error.network',
  request_too_large: 'govue.account.error.generic',
  invalid_argument: 'govue.account.error.generic',
  internal: 'govue.account.error.generic',
} as const

/** The name of the field a wrong current password is shown on. */
const PASSWORD_FIELD = 'current_password'

/** The text of a detail the server put on a field, or undefined. */
function detailText(field: string, code: string, t: Translate): string | undefined {
  if (field === 'new_password' && code === 'too_short') {
    return t('govue.account.error.passwordTooShort', { min: MIN_PASSWORD_LENGTH })
  }
  if (field === 'new_password' && code === 'too_long') {
    return t('govue.account.error.passwordTooLong')
  }
  if (field === 'new_password') {
    return t('govue.account.error.passwordInvalid')
  }
  if (field === 'new_email') {
    return t('govue.account.error.emailInvalid')
  }
  return undefined
}

/**
 * localizeAccountError turns whatever a request of the account page threw into
 * the one shape useForm shows, in the visitor's language. The code and the
 * field details decide the text, never the server's message.
 *
 * - A wrong current password lands on the `current_password` field, whatever
 *   the account, since the server has one answer for it.
 * - A 429 names the wait from `retryAfter` when there is one.
 * - A 403 that is no wrong password is a refused request. `refusedKey` is the
 *   text of it, for the form that knows more than "reload".
 */
export function localizeAccountError(
  caught: unknown,
  t: Translate,
  refusedKey = 'govue.account.error.crossOrigin',
): ApiError {
  if (!(caught instanceof ApiError)) {
    return new ApiError({
      code: ErrorCode.internal,
      message: t('govue.account.error.generic'),
      cause: caught,
    })
  }
  const base = {
    code: caught.code,
    status: caught.status,
    requestId: caught.requestId,
    retryAfter: caught.retryAfter,
  }

  const fields: Record<string, string> = {}
  for (const [field, code] of Object.entries(caught.details)) {
    const text = detailText(field, code, t)
    if (text) {
      fields[field] = text
    }
  }
  if (Object.keys(fields).length > 0) {
    return new ApiError({ ...base, message: t('govue.account.error.generic'), details: fields })
  }

  if (caught.code === 'invalid_credentials') {
    const text = t(ACCOUNT_PAGE_CODES.invalid_credentials)
    return new ApiError({ ...base, message: text, details: { [PASSWORD_FIELD]: text } })
  }
  if (caught.code === ErrorCode.tooManyRequests && caught.retryAfter !== undefined) {
    return new ApiError({
      ...base,
      message: t('govue.account.error.rateLimitedWait', {
        wait: formatWait(caught.retryAfter, t),
      }),
    })
  }
  const key = (ACCOUNT_PAGE_CODES as Record<string, string>)[caught.code]
  if (key) {
    return new ApiError({ ...base, message: t(key) })
  }
  if (caught.code === ErrorCode.permissionDenied || caught.status === 403) {
    return new ApiError({ ...base, message: t(refusedKey) })
  }
  return new ApiError({ ...base, message: t('govue.account.error.generic') })
}

/** The code of `POST oidc/unlink` for the last sign in method, page.CodeLastSignInMethod. */
export const LAST_SIGN_IN_METHOD = 'last_sign_in_method'

/**
 * localizeUnlinkError is localizeAccountError for `POST oidc/unlink`, which has
 * two answers of its own: the 409 for the last sign in method and the 404 for
 * a link that is gone. Both get a text that says what to do. Every other
 * failure is the shared one, and a 403 that is no wrong password is a refused
 * request.
 */
export function localizeUnlinkError(caught: unknown, t: Translate): ApiError {
  if (caught instanceof ApiError) {
    const base = {
      code: caught.code,
      status: caught.status,
      requestId: caught.requestId,
      retryAfter: caught.retryAfter,
    }
    if (caught.code === LAST_SIGN_IN_METHOD) {
      return new ApiError({ ...base, message: t('govue.account.oidc.lastMethod') })
    }
    if (caught.code === ErrorCode.notFound) {
      return new ApiError({ ...base, message: t('govue.account.oidc.gone') })
    }
  }
  return localizeAccountError(caught, t, 'govue.account.oidc.unlinkRefused')
}

/**
 * takeLinkToken reads the token out of the address of a link from a mail and
 * removes it from the address bar with `history.replaceState`, so neither the
 * history, a bookmark nor a shared screen holds it. It returns the token for
 * the caller to keep in memory, or undefined when there is none, and it never
 * writes it anywhere. Nothing else of the address changes.
 */
export function takeLinkToken(param: string): string | undefined {
  if (typeof window === 'undefined') {
    return undefined
  }
  const url = new URL(window.location.href)
  const token = url.searchParams.get(param)
  if (token === null) {
    return undefined
  }
  url.searchParams.delete(param)
  try {
    window.history.replaceState(window.history.state, '', url.pathname + url.search + url.hash)
  } catch {
    // A browser that refuses the call leaves the address as it is. The token
    // is still not shown or stored by the page.
  }
  return token === '' ? undefined : token
}

/** The outcome of the redirect back from the provider, `?link=`. */
export type LinkOutcome = 'done' | 'failed'

/**
 * readLinkOutcome reads `?link=done` or `?link=failed`. Any other value, and a
 * missing one, is no outcome: the value is shown as a catalogue text and never
 * as it came.
 */
export function readLinkOutcome(search: string): LinkOutcome | undefined {
  const value = new URLSearchParams(search).get('link')
  return value === 'done' || value === 'failed' ? value : undefined
}

/**
 * formatDue names the time a deletion is due in the visitor's language, or
 * undefined when the server's value is no date.
 */
export function formatDue(due: string, locale: string): string | undefined {
  const date = new Date(due)
  if (Number.isNaN(date.getTime())) {
    return undefined
  }
  try {
    return new Intl.DateTimeFormat(locale, { dateStyle: 'long', timeStyle: 'short' }).format(date)
  } catch {
    return undefined
  }
}

/**
 * providerUrl accepts the redirect of `POST oidc/link` only when it is an
 * absolute https address. Anything else, a plain http or a `javascript:` URL
 * included, is never navigated to.
 */
export function providerUrl(value: unknown): string | undefined {
  if (typeof value !== 'string') {
    return undefined
  }
  try {
    const url = new URL(value)
    return url.protocol === 'https:' ? url.href : undefined
  } catch {
    return undefined
  }
}
