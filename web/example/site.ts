// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

/**
 * The SSR entry of the example site, the shape a site hands to
 * `govue-prerender --out-dir`. A real site imports from
 * `@ostendorf-cloud/govue` and `@ostendorf-cloud/govue/server` instead of the
 * relative paths. After the prerender a site runs
 * `govue-check-legal --dir <out-dir>`.
 */

import { h, type Component } from 'vue'

import { render } from '../src/entry-server'
import { legalRouteDefs, legalRoutes, type LegalPages } from '../src/i18n/legal'
import { createGovueI18n } from '../src/i18n/plugin'
import type { LocalizedRoute, RouteDef } from '../src/i18n/routes'
import { localizedFiles, type PrerenderFile } from '../src/localizedFiles'
import AccountPage from './AccountPage.vue'
import ContactPage from './ContactPage.vue'
import DeleteRevokePage from './DeleteRevokePage.vue'
import EmailConfirmPage from './EmailConfirmPage.vue'
import HeroPage from './HeroPage.vue'
import HomePage from './HomePage.vue'
import PlaceholderAgreementPage from './PlaceholderAgreementPage.vue'
import PlaceholderLegalPage from './PlaceholderLegalPage.vue'

export const ORIGIN = 'https://example.com'

/**
 * The placeholder of `operator.Inject` in the Go example, `operatorPlaceholder`
 * in example/frontend.go. A build with the operator tokens carries it in the
 * head of the imprint and the privacy page, because the Go example fills both.
 */
export const OPERATOR_PLACEHOLDER = '__GOVUE_EXAMPLE_OPERATOR__'

export interface SiteOptions {
  /**
   * Writes the tokens of `operator.Fill` and the meta tag of
   * `operator.Inject` into the imprint and the privacy page. Off by default:
   * a page with tokens must be served by a server that fills them, or a
   * visitor reads the raw tokens.
   */
  operatorTokens?: boolean
}

/**
 * One component per legal page. Leave terms out for a site without terms and
 * the agreement out for a site without an agreement document.
 */
function legalPages(operatorTokens: boolean): LegalPages<Component> {
  const operator = operatorTokens ? 'tokens' : undefined
  return {
    imprint: { render: () => h(PlaceholderLegalPage, { page: 'imprint', operator }) },
    privacy: { render: () => h(PlaceholderLegalPage, { page: 'privacy', operator }) },
    terms: { render: () => h(PlaceholderLegalPage, { page: 'terms' }) },
    agreement: { render: () => h(PlaceholderAgreementPage) },
  }
}

export const routes: RouteDef[] = [
  { path: '/', public: true },
  { path: '/contact', public: true },
  { path: '/hero', public: true },
  // The account pages are public here only so that the example prerenders them.
  // A real site keeps the account view behind its session.
  { path: '/account', public: true },
  { path: '/confirm-email', public: true },
  { path: '/cancel-deletion', public: true },
  ...legalRouteDefs(legalPages(false)),
]

function componentFor(variant: LocalizedRoute, pages: LegalPages<Component>): Component {
  if (variant.source === '/contact') {
    return ContactPage
  }
  if (variant.source === '/hero') {
    return HeroPage
  }
  if (variant.source === '/account') {
    return AccountPage
  }
  if (variant.source === '/confirm-email') {
    return EmailConfirmPage
  }
  if (variant.source === '/cancel-deletion') {
    return DeleteRevokePage
  }
  // The records a router would get, used here to find the page of a variant.
  return legalRoutes(pages).find((record) => record.path === variant.path)?.component ?? HomePage
}

/** isOperatorPage reports the imprint and the privacy file of a language. */
export function isOperatorPage(path: string): boolean {
  return /^[a-z]{2}\/(imprint|privacy)\/index\.html$/.test(path)
}

/**
 * files is what `govue-prerender` calls. Without options it reads
 * `OPERATOR_PAGES` from the environment of the build, the same switch the Go
 * example reads at start, and writes the tokens only when it is exactly
 * `true`.
 */
export async function files(
  template: string,
  options: SiteOptions = { operatorTokens: process.env.OPERATOR_PAGES === 'true' },
): Promise<PrerenderFile[]> {
  const operatorTokens = options.operatorTokens === true
  const pages = legalPages(operatorTokens)
  const built = await localizedFiles(routes, {
    origin: ORIGIN,
    template,
    render: (variant) =>
      render(componentFor(variant, pages), {
        setup: (app) => {
          app.use(createGovueI18n({ locale: variant.locale }))
        },
      }),
  })
  if (!operatorTokens) {
    return built
  }
  const meta = `<meta name="operator" content="${OPERATOR_PLACEHOLDER}">`
  return built.map((file) =>
    isOperatorPage(file.path)
      ? { ...file, content: file.content.replace('</head>', `${meta}</head>`) }
      : file,
  )
}
