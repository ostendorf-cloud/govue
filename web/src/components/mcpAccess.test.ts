// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest'

import { formatDay, liveTokens, middleLifetime, tokenStatus, type McpToken } from './mcpAccess'

const NOW = Date.parse('2026-12-01T12:00:00Z')

function token(overrides: Partial<McpToken> = {}): McpToken {
  return {
    id: 't',
    name: 'Laptop',
    scope: 'read',
    created: '2026-11-01T12:00:00Z',
    expires: '2027-01-01T12:00:00Z',
    ...overrides,
  }
}

describe('tokenStatus', () => {
  it('is active before the expiry and expired from it on', () => {
    expect(tokenStatus(token(), NOW)).toBe('active')
    expect(tokenStatus(token({ expires: '2026-12-01T12:00:01Z' }), NOW)).toBe('active')
    expect(tokenStatus(token({ expires: '2026-12-01T12:00:00Z' }), NOW)).toBe('expired')
  })

  it('is revoked even when the token has expired too', () => {
    expect(tokenStatus(token({ revoked: '2026-11-02T12:00:00Z' }), NOW)).toBe('revoked')
    expect(
      tokenStatus(token({ revoked: '2026-11-02T12:00:00Z', expires: '2026-11-03T12:00:00Z' }), NOW),
    ).toBe('revoked')
  })

  it('counts a null revoked time as not revoked', () => {
    expect(tokenStatus(token({ revoked: null }), NOW)).toBe('active')
  })

  it('counts a time that is no date as not expired', () => {
    expect(tokenStatus(token({ expires: 'soon' }), NOW)).toBe('active')
  })
})

describe('liveTokens', () => {
  it('counts the active tokens only', () => {
    const tokens = [
      token({ id: 'a' }),
      token({ id: 'b', expires: '2026-11-15T12:00:00Z' }),
      token({ id: 'c', revoked: '2026-11-20T12:00:00Z' }),
    ]

    expect(liveTokens(tokens, NOW)).toBe(1)
    expect(liveTokens([], NOW)).toBe(0)
  })
})

describe('middleLifetime', () => {
  it('picks the middle one of an odd list', () => {
    expect(middleLifetime([7, 30, 90])).toBe(30)
    expect(middleLifetime([1, 7, 30, 90, 365])).toBe(30)
  })

  it('picks the lower middle one of an even list', () => {
    expect(middleLifetime([30, 90])).toBe(30)
    expect(middleLifetime([1, 7, 30, 90])).toBe(7)
  })

  it('takes the list in the order the app passed it', () => {
    expect(middleLifetime([90, 7, 30])).toBe(7)
  })

  it('has none for an empty list', () => {
    expect(middleLifetime([])).toBeUndefined()
    expect(middleLifetime([14])).toBe(14)
  })
})

describe('formatDay', () => {
  it('names the date in the language', () => {
    expect(formatDay('2026-12-01T12:00:00Z', 'en')).toBe('Dec 1, 2026')
    expect(formatDay('2026-12-01T12:00:00Z', 'de')).toBe('01.12.2026')
  })

  it('gives back what is no date', () => {
    expect(formatDay('soon', 'en')).toBe('soon')
  })

  it('gives back the text for a locale it cannot use', () => {
    expect(formatDay('2026-12-01T12:00:00Z', 'not a locale!')).toBe('2026-12-01T12:00:00Z')
  })
})
