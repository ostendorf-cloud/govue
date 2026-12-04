// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

/**
 * What the tests of the account page components share: a client on the fake
 * server, the languages and the colour modes every control is checked in, and
 * the check that a component names no colour of its own.
 */

import { beforeEach } from 'vitest'

import { createClient, type ApiClient, type ClientOptions } from '../src/api/client'
import { resetThemeForTests, useTheme } from '../src/composables/useTheme'
import { createGovueI18n } from '../src/i18n/plugin'
import type { FakeAccountServer } from './accountPageServerFake'

/** A client whose fetch is the fake server. */
export function clientFor(
  server: FakeAccountServer,
  options: Partial<ClientOptions> = {},
): ApiClient {
  return createClient({ fetch: server.fetch, ...options })
}

/**
 * The identities of an account with two links, as `oidc.identities` of the
 * info answer has them: an opaque handle and the provider's name and label.
 */
export const TWO_IDENTITIES = [
  { id: 'h-keycloak', provider: 'keycloak', label: 'Keycloak' },
  { id: 'h-cloud', provider: 'example-cloud', label: 'Example Cloud' },
]

/** The `info` option of a server whose account can unlink. */
export function unlinkInfo(
  identities: Array<{ id: string; provider?: string; label?: string }> = TWO_IDENTITIES,
) {
  return {
    oidc: { enabled: true, linked: identities.length > 0, unlink: true, identities },
  }
}

export type Language = 'en' | 'de' | 'de-formal'

/** The mount option that installs the language layer in a language. */
export function inLanguage(language: Language) {
  const plugin =
    language === 'de-formal'
      ? createGovueI18n({ locale: 'de', formality: 'formal' })
      : createGovueI18n({ locale: language })
  return { global: { plugins: [plugin] } }
}

/** Every language a control is checked in. */
export const LANGUAGES: Language[] = ['en', 'de', 'de-formal']

export type Mode = 'light' | 'dark'

export const MODES: Mode[] = ['light', 'dark']

/** Pins the shared theme to a mode, as the theme switch does. */
export function pinMode(mode: Mode): void {
  useTheme().setMode(mode)
}

/** Registers the reset of the shared theme state around each test. */
export function resetThemeBetweenTests(): void {
  beforeEach(() => {
    resetThemeForTests()
    localStorage.clear()
  })
}

/**
 * A class that names a palette colour or a literal value instead of a role
 * token: `text-red-600`, `bg-white`, `border-[#fff]`. A component carries none
 * of them, so a theme and a mode can change every colour.
 */
const OWN_COLOUR =
  /(?:^|[:\s-])(?:slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose|white|black)(?:-\d+)?(?:$|\s|\/)|\[#|\[rgb|\[hsl|\[oklch/

/** The classes under a container that name a colour of their own. */
export function ownColourClasses(container: Element): string[] {
  const found: string[] = []
  for (const element of [container, ...container.querySelectorAll('*')]) {
    const names = element.getAttribute('class')?.split(/\s+/) ?? []
    for (const name of names) {
      if (/^(?:[a-z-]+:)*(?:bg|text|border|ring|fill|stroke|outline|from|to|via)-/.test(name)) {
        if (OWN_COLOUR.test(name.replace(/^(?:[a-z-]+:)*/, ''))) {
          found.push(name)
        }
      }
    }
  }
  return found
}
