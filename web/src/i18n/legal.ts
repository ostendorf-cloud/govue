// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

/**
 * Legal pages: the imprint, the privacy statement and the terms of a site, on
 * one fixed set of paths in every language.
 *
 * govue carries the structure only: the paths, the route records, the footer
 * links and, in GovueLegalPage, the page shell. The text is the site's own.
 *
 * The canonical page is /<code>/<page>, such as /de/imprint, the same scheme
 * localizeRoutes gives every public route. The Go package language redirects
 * /imprint, /impressum and the other short paths to it.
 *
 * Pure TypeScript with no Vue import, like routes.ts.
 */

import { localeCodes, type LocaleCode } from './catalogues'
import type { RouteDef } from './routes'

/** The legal pages in the order a footer lists them. */
export const LEGAL_PAGES = ['imprint', 'privacy', 'terms', 'agreement'] as const

export type LegalPage = (typeof LEGAL_PAGES)[number]

/**
 * The pages of a site. Imprint and privacy are required, terms is optional:
 * only a site that sells something has terms. It passes terms here and sets
 * Terms on the Go side. The agreement is optional too, a document such as a
 * data processing agreement that GovueAgreementPage renders. It has no
 * redirect and no Go setting, and the frontend serves it like any page of the
 * sitemap.
 */
export interface LegalPages<C = unknown> {
  imprint: C
  privacy: C
  terms?: C
  agreement?: C
}

/**
 * One page in one language, shaped like a vue-router route record, so a site
 * with vue-router passes the list to createRouter as it is. govue does not
 * depend on vue-router.
 */
export interface LegalRouteRecord<C = unknown> {
  /** The canonical path, such as `/de/imprint`. */
  path: string
  /** Unique per page and language, such as `govue-legal-imprint-de`. */
  name: string
  component: C
  meta: { locale: LocaleCode; legalPage: LegalPage }
}

/** A link of the footer, the same shape GovueFooter takes. */
export interface LegalLink {
  page: LegalPage
  href: string
  label: string
}

/** The pages present in pages, in footer order. */
function presentPages(pages: { terms?: unknown; agreement?: unknown }): LegalPage[] {
  return LEGAL_PAGES.filter(
    (page) =>
      (page !== 'terms' || pages.terms !== undefined) &&
      (page !== 'agreement' || pages.agreement !== undefined),
  )
}

/**
 * The canonical path of one legal page in one language. Both arguments come
 * from fixed lists, so the result is one of a fixed set of paths. An unknown
 * page or code throws.
 */
export function legalPath(page: LegalPage, locale: LocaleCode): string {
  if (!LEGAL_PAGES.includes(page)) {
    throw new Error(`govue legal: unknown page ${JSON.stringify(page)}`)
  }
  if (!localeCodes.includes(locale)) {
    throw new Error(`govue legal: unknown language ${JSON.stringify(locale)}`)
  }
  return `/${locale}/${page}`
}

/**
 * The route table entries of the legal pages, for localizeRoutes,
 * localizedFiles and sitemapXml: `{ path: '/imprint', public: true }` and so
 * on. Terms and the agreement are included only when pages has them.
 */
export function legalRouteDefs(pages: { terms?: unknown; agreement?: unknown }): RouteDef[] {
  return presentPages(pages).map((page) => ({ path: `/${page}`, public: true }))
}

/**
 * One route record per legal page and language, for a site's router or its
 * render callback. imprint and privacy are required.
 */
export function legalRoutes<C>(pages: LegalPages<C>): LegalRouteRecord<C>[] {
  for (const page of ['imprint', 'privacy'] as const) {
    if (pages[page] === undefined || pages[page] === null) {
      throw new Error(`govue legal: the ${page} page is required`)
    }
  }
  const records: LegalRouteRecord<C>[] = []
  for (const page of presentPages(pages)) {
    const component = pages[page] as C
    for (const locale of localeCodes) {
      records.push({
        path: legalPath(page, locale),
        name: `govue-legal-${page}-${locale}`,
        component,
        meta: { locale, legalPage: page },
      })
    }
  }
  return records
}

const QUAD = /^(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)$/

/**
 * The origin of a landing site, such as `https://example.com`, with no
 * trailing slash. The rules are those of `LegalConfig.Origin` in the Go
 * package language: http or https, an ASCII host without the characters
 * `<>^|{}[]` and the backtick outside an IPv6 address in brackets, no
 * credentials, query, fragment or path, and a port from 1 to 65535. The result
 * is in lower case. This function and `legalOrigin` in the Go package accept and
 * refuse the same inputs, and both test tables list the same rows. An empty
 * string stays empty. Anything else throws an error that does not quote the
 * value.
 */
export function legalOrigin(raw: string): string {
  if (raw === '') return ''
  const refuse = (): never => {
    throw new Error('govue legal: the origin must be http or https, with a host and no path')
  }
  // Printable ASCII only, and no backslash, escape, credentials marker or
  // character that the Go parser refuses in a host, so the URL parser cannot
  // read the value differently than the Go side.
  if (/[^\x21-\x7e]|[\\%@?#{}`]|:\/?$/.test(raw)) return refuse()
  // The raw shape is scheme://authority with one optional trailing slash. The
  // URL parser would also read `https:example.com` or a dot segment path as an
  // origin, which the Go side refuses.
  if (!/^https?:\/\/[^/]+\/?$/i.test(raw)) return refuse()
  let url: URL
  try {
    url = new URL(raw)
  } catch {
    return refuse()
  }
  if (
    (url.protocol !== 'http:' && url.protocol !== 'https:') ||
    url.host === '' ||
    url.username !== '' ||
    url.password !== '' ||
    url.search !== '' ||
    url.hash !== '' ||
    (url.pathname !== '/' && url.pathname !== '')
  ) {
    return refuse()
  }
  // The URL parser drops a default port, so the port is read from the raw
  // value, like the Go side does.
  const port = /:(\d+)\/?$/.exec(raw)
  if (port && (Number(port[1]) < 1 || Number(port[1]) > 65535)) return refuse()
  // A host whose last label is a number, such as 256.1.1.1 or 0x7f.1, must be
  // a dotted quad with decimal parts from 0 to 255 and no leading zero. The
  // URL parser would read 0x7f.1 as 127.0.0.1, the Go side refuses it.
  const host = raw
    .replace(/^https?:\/\//i, '')
    .replace(/\/$/, '')
    .replace(/:\d+$/, '')
  if (!host.startsWith('[')) {
    const label = host.replace(/\.$/, '').split('.').pop() as string
    if (/^(\d+|0x[0-9a-f]*)$/i.test(label) && !QUAD.test(host)) return refuse()
  }
  // Scheme and host in lower case as written, with no host rewriting such as
  // the compressed IPv6 form or the dotted IPv4 form of a number host.
  return raw.replace(/\/$/, '').toLowerCase()
}

/**
 * The footer links of the given pages in one language. t reads the label,
 * `govue.legal.link.<page>`, from the language layer. With origin the links are
 * absolute, for a site whose legal pages live on a landing site, see
 * `legalOrigin`.
 */
export function legalLinks(
  locale: LocaleCode,
  pages: readonly LegalPage[],
  t: (key: string) => string,
  origin = '',
): LegalLink[] {
  const prefix = legalOrigin(origin)
  return LEGAL_PAGES.filter((page) => pages.includes(page)).map((page) => ({
    page,
    href: prefix + legalPath(page, locale),
    label: t(`govue.legal.link.${page}`),
  }))
}
