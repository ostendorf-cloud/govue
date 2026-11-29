// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

/** Why GovueFileInput turned a file down before it was ever sent. */
export type FileRejection = 'type' | 'size'

/** The tokens of an `accept` attribute: lower case, trimmed, none empty. */
function acceptTokens(accept: string | undefined): string[] {
  return (accept ?? '')
    .split(',')
    .map((token) => token.trim().toLowerCase())
    .filter((token) => token !== '')
}

/**
 * matchesAccept applies an `accept` list the way the browser's picker does:
 * `.png` matches the file name, `image/png` the exact type and `image/*` the
 * family. A file whose type the browser did not name matches by extension
 * only. An empty list accepts everything. This is a convenience for the
 * visitor, never a check: the server decides what it takes.
 */
export function matchesAccept(file: { name: string; type: string }, accept?: string): boolean {
  const tokens = acceptTokens(accept)
  if (tokens.length === 0) {
    return true
  }
  const name = file.name.toLowerCase()
  const type = file.type.toLowerCase()
  return tokens.some((token) => {
    if (token.startsWith('.')) {
      return name.endsWith(token)
    }
    if (token.endsWith('/*')) {
      return type.startsWith(token.slice(0, -1))
    }
    return type === token
  })
}

/**
 * acceptLabels turns an `accept` list into the short names a visitor reads:
 * `image/png` is PNG, `.pdf` is PDF, `image/*` is image. Duplicates drop out.
 */
export function acceptLabels(accept?: string): string[] {
  const labels = acceptTokens(accept).map((token) => {
    if (token.startsWith('.')) {
      return token.slice(1).toUpperCase()
    }
    if (token.endsWith('/*')) {
      return token.slice(0, -2)
    }
    const subtype = token.slice(token.indexOf('/') + 1)
    // A structured suffix such as svg+xml reads as its first part.
    return subtype.split('+')[0].toUpperCase()
  })
  return [...new Set(labels)]
}

const UNITS = ['B', 'KB', 'MB', 'GB'] as const

/** formatBytes writes a size with 1024 steps and at most one decimal. */
export function formatBytes(bytes: number, locale = 'en'): string {
  let value = Math.max(0, bytes)
  let unit = 0
  while (value >= 1024 && unit < UNITS.length - 1) {
    value /= 1024
    unit++
  }
  const number = new Intl.NumberFormat(locale, { maximumFractionDigits: unit === 0 ? 0 : 1 })
  return `${number.format(value)} ${UNITS[unit]}`
}
