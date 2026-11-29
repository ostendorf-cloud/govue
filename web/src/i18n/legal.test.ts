// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest'

import { catalogues, localeCodes, type LocaleCode } from './catalogues'
import {
  LEGAL_PAGES,
  legalLinks,
  legalOrigin,
  legalPath,
  legalRouteDefs,
  legalRoutes,
  type LegalPage,
} from './legal'
import type { MessageTree } from './messages'
import { localizeRoutes, validateRoutes } from './routes'

function text(code: LocaleCode, key: string): string {
  let node: string | MessageTree | undefined = catalogues[code].messages
  for (const part of key.split('.')) {
    node = typeof node === 'object' ? node[part] : undefined
  }
  if (typeof node !== 'string') throw new Error(`no text ${code} ${key}`)
  return node
}

describe('legalPath', () => {
  it('builds the canonical path of every page and language', () => {
    expect(legalPath('imprint', 'de')).toBe('/de/imprint')
    expect(legalPath('privacy', 'en')).toBe('/en/privacy')
    expect(legalPath('terms', 'de')).toBe('/de/terms')
    expect(legalPath('agreement', 'en')).toBe('/en/agreement')
  })

  it('throws for a page or language outside the fixed lists', () => {
    expect(() => legalPath('//evil.example' as LegalPage, 'de')).toThrow(/unknown page/)
    expect(() => legalPath('imprint', 'fr' as LocaleCode)).toThrow(/unknown language/)
    expect(() => legalPath('imprint', '/evil' as LocaleCode)).toThrow(/unknown language/)
  })
})

describe('legalRouteDefs', () => {
  it('gives imprint, privacy and terms as public routes', () => {
    expect(legalRouteDefs({ terms: {} })).toEqual([
      { path: '/imprint', public: true },
      { path: '/privacy', public: true },
      { path: '/terms', public: true },
    ])
  })

  it('leaves terms out when the site has none', () => {
    expect(legalRouteDefs({}).map((r) => r.path)).toEqual(['/imprint', '/privacy'])
  })

  it('adds the agreement after terms, and only when the site has one', () => {
    expect(legalRouteDefs({ agreement: {} })).toEqual([
      { path: '/imprint', public: true },
      { path: '/privacy', public: true },
      { path: '/agreement', public: true },
    ])
    expect(legalRouteDefs({ terms: {}, agreement: {} }).map((r) => r.path)).toEqual([
      '/imprint',
      '/privacy',
      '/terms',
      '/agreement',
    ])
  })

  it('localizes to the canonical paths of the Go redirects', () => {
    const routes = legalRouteDefs({ terms: {} })
    validateRoutes(routes)
    expect(localizeRoutes(routes).map((v) => v.path)).toEqual([
      '/de/imprint',
      '/en/imprint',
      '/de/privacy',
      '/en/privacy',
      '/de/terms',
      '/en/terms',
    ])
  })
})

describe('legalRoutes', () => {
  const imprint = { name: 'Imprint' }
  const privacy = { name: 'Privacy' }
  const terms = { name: 'Terms' }

  it('gives one router record per page and language', () => {
    const records = legalRoutes({ imprint, privacy, terms })
    expect(records).toHaveLength(3 * localeCodes.length)
    expect(records[0]).toEqual({
      path: '/de/imprint',
      name: 'govue-legal-imprint-de',
      component: imprint,
      meta: { locale: 'de', legalPage: 'imprint' },
    })
    expect(records.find((r) => r.path === '/en/terms')?.component).toBe(terms)
    expect(records.find((r) => r.path === '/en/privacy')?.meta).toEqual({
      locale: 'en',
      legalPage: 'privacy',
    })
    expect(new Set(records.map((r) => r.name)).size).toBe(records.length)
  })

  it('leaves terms out when the site has none', () => {
    const records = legalRoutes({ imprint, privacy })
    expect(records.map((r) => r.path)).toEqual([
      '/de/imprint',
      '/en/imprint',
      '/de/privacy',
      '/en/privacy',
    ])
  })

  it('gives the agreement records only when the site has one', () => {
    const agreement = { name: 'Agreement' }
    const records = legalRoutes({ imprint, privacy, agreement })
    expect(records.map((r) => r.path)).toEqual([
      '/de/imprint',
      '/en/imprint',
      '/de/privacy',
      '/en/privacy',
      '/de/agreement',
      '/en/agreement',
    ])
    expect(records[4]).toEqual({
      path: '/de/agreement',
      name: 'govue-legal-agreement-de',
      component: agreement,
      meta: { locale: 'de', legalPage: 'agreement' },
    })
    expect(legalRoutes({ imprint, privacy, terms, agreement })).toHaveLength(
      LEGAL_PAGES.length * localeCodes.length,
    )
  })

  it('requires imprint and privacy', () => {
    expect(() => legalRoutes({ imprint, privacy: undefined as unknown as object })).toThrow(
      /privacy page is required/,
    )
    expect(() => legalRoutes({ imprint: null as unknown as object, privacy })).toThrow(
      /imprint page is required/,
    )
  })
})

describe('legalLinks', () => {
  for (const code of localeCodes) {
    it(`links the pages in ${code} with the catalogue labels`, () => {
      const links = legalLinks(code, ['terms', 'imprint', 'privacy'], (key) => text(code, key))
      expect(links).toEqual([
        {
          page: 'imprint',
          href: `/${code}/imprint`,
          label: text(code, 'govue.legal.link.imprint'),
        },
        {
          page: 'privacy',
          href: `/${code}/privacy`,
          label: text(code, 'govue.legal.link.privacy'),
        },
        { page: 'terms', href: `/${code}/terms`, label: text(code, 'govue.legal.link.terms') },
      ])
    })
  }

  it('lists the agreement after terms', () => {
    const links = legalLinks('de', ['agreement', 'terms', 'imprint'], (k) => k)
    expect(links.map((l) => l.href)).toEqual(['/de/imprint', '/de/terms', '/de/agreement'])
    expect(links[2].label).toBe('govue.legal.link.agreement')
  })

  it('links only the pages asked for', () => {
    expect(legalLinks('en', ['imprint'], (k) => k).map((l) => l.href)).toEqual(['/en/imprint'])
  })

  it('makes the links absolute with an origin', () => {
    const links = legalLinks(
      'de',
      ['imprint', 'privacy', 'terms'],
      (k) => k,
      'https://example.com/',
    )
    expect(links.map((l) => l.href)).toEqual([
      'https://example.com/de/imprint',
      'https://example.com/de/privacy',
      'https://example.com/de/terms',
    ])
  })

  it('keeps the paths for an empty origin', () => {
    expect(legalLinks('en', ['privacy'], (k) => k, '').map((l) => l.href)).toEqual(['/en/privacy'])
  })

  it('refuses an invalid origin', () => {
    expect(() => legalLinks('en', ['imprint'], (k) => k, 'example.com')).toThrow(/origin/)
  })
})

describe('legalOrigin', () => {
  it.each([
    ['https://example.com', 'https://example.com'],
    ['https://example.com/', 'https://example.com'],
    ['http://localhost:5173', 'http://localhost:5173'],
    ['https://xn--bcher-kva.de', 'https://xn--bcher-kva.de'],
    ['http://[::1]:8080/', 'http://[::1]:8080'],
    ['', ''],
    // The same rows as TestLegalConfig_Origin in language/legal_test.go.
    ['http://[::1]:8080', 'http://[::1]:8080'],
    ['http://[::1]', 'http://[::1]'],
    ['HTTPS://Example.COM/', 'https://example.com'],
    ['https://EXAMPLE.com:8443', 'https://example.com:8443'],
    ['https://example.com:443', 'https://example.com:443'],
    ['https://example.com:1', 'https://example.com:1'],
    ['https://example.com:65535', 'https://example.com:65535'],
    ['http://example.com:0080', 'http://example.com:0080'],
    ['https://192.168.0.1:8443', 'https://192.168.0.1:8443'],
    ['https://sub.example.com', 'https://sub.example.com'],
    ['https://example.com.', 'https://example.com.'],
    ['https://exa_mple.com', 'https://exa_mple.com'],
    ['https://xn--bcher-kva.de:444', 'https://xn--bcher-kva.de:444'],
    ['https://1.2.3.4', 'https://1.2.3.4'],
    ['https://255.255.255.255:1', 'https://255.255.255.255:1'],
    ['http://[::ffff:1.2.3.4]', 'http://[::ffff:1.2.3.4]'],
    ['https://[2001:DB8::1]:8443', 'https://[2001:db8::1]:8443'],
    ['https://1example.com', 'https://1example.com'],
    ['https://a1.2b.com', 'https://a1.2b.com'],
  ])('accepts %j', (raw, want) => {
    expect(legalOrigin(raw)).toBe(want)
  })

  it.each([
    'example.com',
    '//example.com',
    '/imprint',
    'ftp://example.com',
    'javascript:alert(1)',
    'https://',
    'https://user@example.com',
    'https://user:secret-4711@example.com',
    'https://example.com?q=secret-4711',
    'https://example.com#secret-4711',
    'https://example.com/path',
    'https://example.com/path/',
    'https://example.com//',
    'https://example.com:',
    'https://exämple.com',
    'https://example.com\\evil.example',
    'https://exa mple.com',
    ' https://example.com',
    'https://example.com\n',
    'https://example.com%2eevil.example',
    // The same rows as TestLegalConfig_Origin in language/legal_test.go.
    'https:example.com',
    'https:/example.com',
    'https:///example.com',
    'https://example.com/.',
    'https://example.com/..',
    'https://example.com/./',
    'https://example.com/../',
    'https://example.com:0',
    'https://example.com:00',
    'https://example.com:65536',
    'https://example.com:99999',
    'https://example.com:99999999999999999999',
    'https://example.com:-1',
    'https://example.com:+1',
    'https://:443',
    'https://@example.com',
    'https://example.com/x?y=1',
    'https://example.com/?x',
    'https://[::1',
    'https://[]',
    'https://[::1]x',
    'https://[::1]:',
    'https://exa<mple.com',
    'https://exa>mple.com',
    'https://exa^mple.com',
    'https://exa|mple.com',
    'https://exa]mple.com',
    'https://exa{mple.com',
    'https://exa}mple.com',
    'https://exa`mple.com',
    'https://example.com\t',
    'https://example\x00.com',
    'https://example.com\x7f',
    'https://example.com\u{200b}',
    'https://256.1.1.1',
    'https://1.2.3.4.5',
    'https://0x7f.1',
    'https://01.2.3.4',
    'https://1.2.3.4.',
    'https://1.2.3',
    'https://12345',
    'https://0x',
    'https://example.0x1f',
    'https://[1.2.3.4]',
    'https://[zzzz]',
    'https://[1:2:3]',
    'https://[v1.x]',
    'https://[::1%25eth0]',
    'https://[::1]:99999',
    'https://1.2.3.4:0',
    'https://example.com:80:80',
  ])('refuses %j without quoting it', (raw) => {
    let message = ''
    try {
      legalOrigin(raw)
    } catch (e) {
      message = (e as Error).message
    }
    expect(message).not.toBe('')
    expect(message).not.toContain('example')
    expect(message).not.toContain('secret-4711')
  })
})

describe('legal catalogue texts', () => {
  it('names every page in both languages', () => {
    expect(text('de', 'govue.legal.link.imprint')).toBe('Impressum')
    expect(text('de', 'govue.legal.link.privacy')).toBe('Datenschutz')
    expect(text('de', 'govue.legal.link.terms')).toBe('AGB')
    expect(text('en', 'govue.legal.link.imprint')).toBe('Imprint')
    expect(text('en', 'govue.legal.link.privacy')).toBe('Privacy')
    expect(text('en', 'govue.legal.link.terms')).toBe('Terms')
    expect(text('de', 'govue.legal.link.agreement')).toBe('Vereinbarung')
    expect(text('en', 'govue.legal.link.agreement')).toBe('Agreement')
    for (const code of localeCodes) {
      for (const page of LEGAL_PAGES) {
        expect(text(code, `govue.legal.title.${page}`)).not.toBe('')
      }
      expect(text(code, 'govue.legal.back')).not.toBe('')
    }
  })
})
