// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

/**
 * The plain parts of GovueMcpAccess: the shapes the app passes in and the few
 * rules that need no template. See "The shared component" in
 * docs/concepts/mcp-access.md.
 */

/** One tool of the app's MCP server, already in the page language. */
export interface McpTool {
  name: string
  description: string
}

/** One scope of the app, with a label and a description in the page language. */
export interface McpScope {
  name: string
  label: string
  description: string
}

/**
 * One token of the owner. It never holds the secret: the app has no way to read
 * it again after the mint, and neither does this component.
 */
export interface McpToken {
  id: string
  name: string
  scope: string
  /** An ISO 8601 time. */
  created: string
  /** An ISO 8601 time. */
  expires: string
  /** An ISO 8601 time, set once the token is revoked. */
  revoked?: string | null
}

/** The call of the app that is running. */
export type McpBusy = 'mint' | 'revoke'

/**
 * The ways an app maps its error. `tokenLimit` is the 409 `token_limit` of a
 * mint: the server counts every token that is not revoked, an expired one
 * included.
 */
export type McpProblem = 'failed' | 'rateLimited' | 'tokenLimit'

/** What the `mint` event carries. */
export interface McpMint {
  name: string
  scope: string
  /** The lifetime in days, one of the `lifetimes` the app passed. */
  lifetime: number
}

export type McpTokenStatus = 'active' | 'expired' | 'revoked'

/**
 * tokenStatus is the one status word of a row. A revoked token is revoked even
 * when it has also expired. A time that is no date counts as not expired, so a
 * token the page cannot judge still counts against the limit.
 */
export function tokenStatus(token: McpToken, now: number): McpTokenStatus {
  if (token.revoked) {
    return 'revoked'
  }
  const expires = Date.parse(token.expires)
  if (!Number.isNaN(expires) && expires <= now) {
    return 'expired'
  }
  return 'active'
}

/**
 * liveTokens counts the tokens that still open the endpoint. It is not the
 * count of the limit: the server also counts an expired token that is not
 * revoked, and the component never decides the limit itself.
 */
export function liveTokens(tokens: readonly McpToken[], now: number): number {
  return tokens.filter((token) => tokenStatus(token, now) === 'active').length
}

/**
 * middleLifetime is the lifetime the form starts with: the middle one of the
 * list in the order the app passed it, the lower one of two when the count is
 * even, so the default never leans to the longer life. Decision 4.
 */
export function middleLifetime(lifetimes: readonly number[]): number | undefined {
  return lifetimes[Math.floor((lifetimes.length - 1) / 2)]
}

/** formatDay names a date in the visitor's language, or gives the text back. */
export function formatDay(value: string, locale: string): string {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) {
    return value
  }
  try {
    return new Intl.DateTimeFormat(locale, { dateStyle: 'medium' }).format(date)
  } catch {
    return value
  }
}
