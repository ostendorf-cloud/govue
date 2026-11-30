// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest'

import { ApiError } from '../api/errors'
import { catalogues } from '../i18n/catalogues'
import {
  ACCOUNT_PAGE_CODES,
  formatDue,
  localizeAccountError,
  providerUrl,
  readLinkOutcome,
  takeLinkToken,
} from './accountPage'

const en = catalogues.en.messages

/** The English text of a key, with its named values filled in. */
function t(key: string, named?: Record<string, string | number>): string {
  let node: unknown = en
  for (const part of key.split('.')) {
    node = (node as Record<string, unknown> | undefined)?.[part]
  }
  if (typeof node !== 'string') {
    return key
  }
  return node.replace(/\{(\w+)\}/g, (match, name: string) =>
    named && name in named ? String(named[name]) : match,
  )
}

function error(
  code: string,
  status: number,
  extra: { details?: Record<string, string>; retryAfter?: number } = {},
) {
  return new ApiError({ code, status, message: 'An English server text.', ...extra })
}

describe('localizeAccountError', () => {
  it('never shows the server message', () => {
    for (const code of Object.keys(ACCOUNT_PAGE_CODES)) {
      const localized = localizeAccountError(error(code, 400), t)
      expect(localized.message, code).not.toContain('English server text')
      expect(localized.message, code).not.toMatch(/^govue\./)
    }
    expect(localizeAccountError(error('something_new', 418), t).message).toBe(
      t('govue.account.error.generic'),
    )
  })

  it('has a catalogue text behind every code it names', () => {
    for (const key of Object.values(ACCOUNT_PAGE_CODES)) {
      expect(t(key), key).not.toBe(key)
    }
  })

  it('puts a wrong current password on its field', () => {
    const localized = localizeAccountError(error('invalid_credentials', 403), t)
    expect(localized.details).toEqual({
      current_password: t('govue.account.error.wrongPassword'),
    })
  })

  it('puts a detail of the new password and of the new address on their fields', () => {
    expect(
      localizeAccountError(
        error('invalid_argument', 400, { details: { new_password: 'too_short' } }),
        t,
      ).details,
    ).toEqual({ new_password: 'The password needs at least 12 characters.' })
    expect(
      localizeAccountError(
        error('invalid_argument', 400, { details: { new_password: 'too_long' } }),
        t,
      ).details,
    ).toEqual({ new_password: t('govue.account.error.passwordTooLong') })
    expect(
      localizeAccountError(error('invalid_argument', 400, { details: { new_password: 'x' } }), t)
        .details,
    ).toEqual({ new_password: t('govue.account.error.passwordInvalid') })
    expect(
      localizeAccountError(error('invalid_argument', 400, { details: { new_email: 'invalid' } }), t)
        .details,
    ).toEqual({ new_email: t('govue.account.error.emailInvalid') })
  })

  it('names the wait of a 429 from retryAfter, and keeps the plain text without one', () => {
    expect(
      localizeAccountError(error('too_many_requests', 429, { retryAfter: 300 }), t).message,
    ).toBe('Too many attempts. Please try again in about 5 minutes.')
    expect(localizeAccountError(error('too_many_requests', 429), t).message).toBe(
      t('govue.account.error.rateLimited'),
    )
  })

  it('maps the codes of the two routes without a session and of a dead session', () => {
    expect(localizeAccountError(error('token_invalid', 400), t).message).toBe(
      t('govue.account.error.tokenInvalid'),
    )
    expect(localizeAccountError(error('unauthenticated', 401), t).message).toBe(
      t('govue.account.error.sessionEnded'),
    )
    expect(localizeAccountError(error('stale', 409), t).message).toBe(
      t('govue.account.error.stale'),
    )
    expect(localizeAccountError(error('password_change_unknown', 500), t).message).toBe(
      t('govue.account.error.passwordUnknown'),
    )
  })

  it('treats a 403 that is no wrong password as a refused request', () => {
    expect(localizeAccountError(error('permission_denied', 403), t).message).toBe(
      t('govue.account.error.crossOrigin'),
    )
    expect(
      localizeAccountError(error('anything', 403), t, 'govue.account.error.signupRefused').message,
    ).toBe(t('govue.account.error.signupRefused'))
  })

  it('keeps the request id and the status, and answers an unknown throw with the generic text', () => {
    const localized = localizeAccountError(
      new ApiError({ code: 'internal', status: 500, message: 'x', requestId: 'req-1' }),
      t,
    )
    expect(localized.requestId).toBe('req-1')
    expect(localized.status).toBe(500)
    expect(localizeAccountError(new Error('boom'), t).message).toBe(
      t('govue.account.error.generic'),
    )
  })
})

describe('takeLinkToken', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    window.history.replaceState(null, '', '/')
  })

  it('reads the token, removes it from the address and keeps the rest', () => {
    window.history.replaceState(null, '', '/confirm?token=abc123&lang=de#top')
    const replace = vi.spyOn(window.history, 'replaceState')

    expect(takeLinkToken('token')).toBe('abc123')

    expect(replace).toHaveBeenCalledTimes(1)
    expect(window.location.search).toBe('?lang=de')
    expect(window.location.hash).toBe('#top')
    expect(window.location.href).not.toContain('abc123')
  })

  it('answers undefined for an address without a token and for an empty one', () => {
    window.history.replaceState(null, '', '/confirm')
    expect(takeLinkToken('token')).toBeUndefined()

    window.history.replaceState(null, '', '/confirm?token=')
    expect(takeLinkToken('token')).toBeUndefined()
    expect(window.location.search).toBe('')
  })

  it('writes the token nowhere', () => {
    window.history.replaceState(null, '', '/confirm?token=abc123')
    const set = vi.spyOn(Storage.prototype, 'setItem')

    takeLinkToken('token')

    expect(set).not.toHaveBeenCalled()
    expect(document.cookie).not.toContain('abc123')
  })

  it('survives a browser that refuses replaceState', () => {
    window.history.replaceState(null, '', '/confirm?token=abc123')
    vi.spyOn(window.history, 'replaceState').mockImplementation(() => {
      throw new DOMException('no', 'SecurityError')
    })

    expect(takeLinkToken('token')).toBe('abc123')
  })
})

describe('readLinkOutcome', () => {
  it('knows done and failed and nothing else', () => {
    expect(readLinkOutcome('?link=done')).toBe('done')
    expect(readLinkOutcome('?x=1&link=failed')).toBe('failed')
    expect(readLinkOutcome('?link=<b>hi</b>')).toBeUndefined()
    expect(readLinkOutcome('?link=')).toBeUndefined()
    expect(readLinkOutcome('')).toBeUndefined()
  })
})

describe('formatDue', () => {
  it('names the time in the language, and refuses what is no date', () => {
    const due = '2026-12-05T10:30:00Z'
    expect(formatDue(due, 'en')).toMatch(/December\s+5,\s+2026/)
    expect(formatDue(due, 'de')).toMatch(/5\.\s+Dezember\s+2026/)
    expect(formatDue('soon', 'en')).toBeUndefined()
    expect(formatDue('', 'en')).toBeUndefined()
  })
})

describe('providerUrl', () => {
  it('accepts an absolute https address and nothing else', () => {
    expect(providerUrl('https://idp.example.test/authorize?state=a')).toBe(
      'https://idp.example.test/authorize?state=a',
    )
    expect(providerUrl('http://idp.example.test/authorize')).toBeUndefined()
    expect(providerUrl('http://localhost:9000/x')).toBeUndefined()
    expect(providerUrl('javascript:alert(1)')).toBeUndefined()
    expect(providerUrl('data:text/html,hi')).toBeUndefined()
    expect(providerUrl('/relative')).toBeUndefined()
    expect(providerUrl('')).toBeUndefined()
    expect(providerUrl(undefined)).toBeUndefined()
    expect(providerUrl(42)).toBeUndefined()
  })
})
