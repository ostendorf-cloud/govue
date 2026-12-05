// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest'

import { readMeta } from './meta'

/** setHead replaces the head with markup, as the server wrote it. */
function setHead(markup: string): void {
  document.head.innerHTML = markup
}

describe('readMeta', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    document.head.innerHTML = ''
  })

  it('reads the content of the tag', () => {
    setHead('<meta name="analytics-website-id" content="3f2a9c1e-7b64">')
    expect(readMeta('analytics-website-id')).toBe('3f2a9c1e-7b64')
  })

  it('reads the value back the way Go escapes it', () => {
    // frontend.InjectMeta writes quotes, ampersands and brackets as entities.
    setHead(
      '<meta name="site" content="a&#34;&amp;&lt;b&gt; &amp;amp; &#39;x&#39;">' +
        '<meta name="other" content="no">',
    )
    expect(readMeta('site')).toBe("a\"&<b> &amp; 'x'")
  })

  it('picks the tag by exact name', () => {
    setHead(
      '<meta name="site-id" content="wrong"><meta name="site" content="right">' +
        '<meta name="SITE" content="wrong">',
    )
    expect(readMeta('site')).toBe('right')
  })

  it('takes a name that a CSS selector would need to escape', () => {
    setHead('<meta name="a.b:c" content="dotted"><meta name="a b" content="spaced">')
    expect(readMeta('a.b:c')).toBe('dotted')
    expect(readMeta('a b')).toBe('spaced')
    expect(readMeta('a"]')).toBeUndefined()
  })

  it('returns undefined for a missing tag', () => {
    setHead('<meta charset="UTF-8"><title>t</title>')
    expect(readMeta('analytics-website-id')).toBeUndefined()
  })

  it('returns undefined for an empty or an absent content', () => {
    setHead('<meta name="empty" content=""><meta name="bare">')
    expect(readMeta('empty')).toBeUndefined()
    expect(readMeta('bare')).toBeUndefined()
  })

  it('keeps a content of one space, the Go side refuses nothing else', () => {
    setHead('<meta name="space" content=" ">')
    expect(readMeta('space')).toBe(' ')
  })

  it('takes the first tag of a name', () => {
    setHead('<meta name="site" content="first"><meta name="site" content="second">')
    expect(readMeta('site')).toBe('first')
  })

  it('returns undefined without a document', () => {
    vi.stubGlobal('document', undefined)
    expect(readMeta('site')).toBeUndefined()
  })
})
