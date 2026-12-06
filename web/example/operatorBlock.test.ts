// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

import { describe, expect, it } from 'vitest'
import { createApp } from 'vue'

import { render } from '../src/entry-server'
import { createGovueI18n } from '../src/i18n/plugin'
import OperatorBlock from './OperatorBlock.vue'
import {
  contentResponsibleOrName,
  derivedToken,
  emailHref,
  fieldToken,
  operatorLines,
  phoneHref,
  type OperatorFacts,
} from './operator'
import fixture from './testdata/operator.json'

// The chain this file closes, with the Go test TestFrontendFillsTheOperator
// in example/operator_test.go:
//
//   1. The prerender writes the block with tokens, pinned here in
//      testdata/operator-block.<lang>.tokens.golden.
//   2. The Go test runs operator.Fill with testdata/operator.json on that file
//      and pins the result in testdata/operator-block.<lang>.filled.golden
//      (`go test ./example -run TestFrontendFillsTheOperator -update`).
//   3. This test renders the block in the browser from the same values and
//      finds the same document as the filled file.
//
// The files end in .golden, not .html, so the formatter keeps them byte for
// byte as the renderer and operator.Fill wrote them.

const facts: OperatorFacts = fixture
const LANGS = ['de', 'en'] as const

function testdata(name: string): string {
  return resolve(import.meta.dirname, 'testdata', name)
}

/**
 * canonical parses markup and writes it back without comments and empty text
 * nodes, so the fragment markers of the server render and the escaping of Go
 * and of the browser do not count. What is left is what a visitor reads.
 */
function canonical(markup: string): string {
  const template = document.createElement('template')
  template.innerHTML = markup
  const walker = document.createTreeWalker(template.content, NodeFilter.SHOW_COMMENT)
  const comments: Node[] = []
  while (walker.nextNode()) comments.push(walker.currentNode)
  for (const comment of comments) comment.parentNode?.removeChild(comment)
  template.content.normalize()
  return template.innerHTML.trim()
}

describe('operator block', () => {
  it.each(LANGS)('prerenders the tokens of operator.Fill and no value (%s)', async (lang) => {
    const html = await render(OperatorBlock, {
      props: { source: 'tokens' },
      setup: (app) => {
        app.use(createGovueI18n({ locale: lang }))
      },
    })

    expect(html).toContain(fieldToken('name'))
    expect(html).toContain(fieldToken('postalCode'))
    expect(html).toContain('__GOVUE_OPERATOR_BEGIN_PHONE__<p>')
    expect(html).toContain('</p>__GOVUE_OPERATOR_END_PHONE__')
    expect(html).not.toContain('Example')
    await expect(html + '\n').toMatchFileSnapshot(testdata(`operator-block.${lang}.tokens.golden`))
  })

  it.each(LANGS)('renders in the browser what operator.Fill writes (%s)', (lang) => {
    const el = document.createElement('div')
    const app = createApp(OperatorBlock, { source: facts })
    app.use(createGovueI18n({ locale: lang }))
    app.mount(el)

    const filled = readFileSync(testdata(`operator-block.${lang}.filled.golden`), 'utf8')
    expect(canonical(el.innerHTML)).toBe(canonical(filled))
    expect(el.textContent).toContain(facts.name)
    app.unmount()
  })

  it('leaves out an optional line without a value', () => {
    const lines = operatorLines(facts, 'en').filter((line) => line.show)
    expect(lines.map((line) => line.key)).toEqual([
      'name',
      'street',
      'place',
      'email',
      'phone',
      'vatId',
      'contentResponsible',
    ])
  })

  it('names every token as operator.Fill does', () => {
    expect(fieldToken('vatId')).toBe('__GOVUE_OPERATOR_VAT_ID__')
    expect(fieldToken('contentResponsible')).toBe('__GOVUE_OPERATOR_CONTENT_RESPONSIBLE__')
    expect(fieldToken('name')).toBe('__GOVUE_OPERATOR_NAME__')
    expect(derivedToken('EMAIL_HREF')).toBe('__GOVUE_OPERATOR_EMAIL_HREF__')
    expect(derivedToken('PHONE_HREF')).toBe('__GOVUE_OPERATOR_PHONE_HREF__')
    expect(derivedToken('CONTENT_RESPONSIBLE_OR_NAME')).toBe(
      '__GOVUE_OPERATOR_CONTENT_RESPONSIBLE_OR_NAME__',
    )
  })

  it.each(LANGS)('prerenders the derived tokens in the right places (%s)', async (lang) => {
    const html = await render(OperatorBlock, {
      props: { source: 'tokens' },
      setup: (app) => {
        app.use(createGovueI18n({ locale: lang }))
      },
    })

    expect(html).toContain('<a href="__GOVUE_OPERATOR_EMAIL_HREF__">__GOVUE_OPERATOR_EMAIL__</a>')
    // The phone link sits inside the PHONE line, so Fill drops it with the line.
    expect(html).toMatch(
      /__GOVUE_OPERATOR_BEGIN_PHONE__<p>[^<]*<a href="__GOVUE_OPERATOR_PHONE_HREF__">__GOVUE_OPERATOR_PHONE__<\/a><\/p>__GOVUE_OPERATOR_END_PHONE__/,
    )
    expect(html).toContain('__GOVUE_OPERATOR_CONTENT_RESPONSIBLE_OR_NAME__</p>')
    expect(html).not.toContain('mailto:')
    expect(html).not.toContain('tel:')
  })

  it('links the fixture as operator.Fill does', () => {
    const lines = operatorLines(facts, 'en')
    expect(lines.find((line) => line.key === 'email')?.href).toBe('mailto:operator@example.com')
    // The fixture has no content responsible, so the name stands in.
    expect(lines.find((line) => line.key === 'contentResponsible')?.text).toBe(
      `Responsible for the content: ${facts.name}`,
    )
    expect(lines.find((line) => line.key === 'phone')?.href).toBe('tel:+00123456')
  })

  it('uses the content responsible when it is set', () => {
    const set: OperatorFacts = { ...facts, contentResponsible: 'Jane Doe' }
    expect(contentResponsibleOrName(set)).toBe('Jane Doe')
    expect(contentResponsibleOrName(facts)).toBe(facts.name)
    expect(operatorLines(set, 'en').find((line) => line.key === 'contentResponsible')?.text).toBe(
      'Responsible for the content: Jane Doe',
    )
  })

  // The same cases as TestOperator_Fill_emailHref and _phoneHref in Go.
  it.each([
    ['operator@example.com', 'mailto:operator@example.com'],
    ['operator+imprint@example.com', 'mailto:operator%2Bimprint@example.com'],
    ['a"b\'c<d>&e@example.com', 'mailto:a%22b%27c%3Cd%3E%26e@example.com'],
    ['a&amp;b&#34;@example.com', 'mailto:a%26amp%3Bb%26%2334%3B@example.com'],
    ['javascript:alert(1)@example.com', 'mailto:javascript%3Aalert%281%29@example.com'],
    ['a?cc=x#y@example.com', 'mailto:a%3Fcc%3Dx%23y@example.com'],
    ['jörg@example.com', 'mailto:j%C3%B6rg@example.com'],
  ])('writes the mail target %s as %s', (email, want) => {
    expect(emailHref(email)).toBe(want)
  })

  it.each([
    ['+49 30 1234-567', 'tel:+49301234567'],
    ['+49 (0) 30 / 1234', 'tel:+490301234'],
    ['030 1234567', 'tel:0301234567'],
    ['49+30 1234', 'tel:49301234'],
    ['+49 "1" <2> & \'3\'', 'tel:+49123'],
    ['javascript:alert(1)', 'tel:1'],
    ['+49 ١٢٣ 7', 'tel:+497'],
  ])('writes the phone target %s as %s', (phone, want) => {
    expect(phoneHref(phone)).toBe(want)
  })
})
