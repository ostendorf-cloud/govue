// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

import { describe, expect, it } from 'vitest'
import { createApp } from 'vue'

import { render } from '../src/entry-server'
import { createGovueI18n } from '../src/i18n/plugin'
import OperatorBlock from './OperatorBlock.vue'
import { fieldToken, operatorLines, type OperatorFacts } from './operator'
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
    ])
  })

  it('names every token as operator.Fill does', () => {
    expect(fieldToken('vatId')).toBe('__GOVUE_OPERATOR_VAT_ID__')
    expect(fieldToken('contentResponsible')).toBe('__GOVUE_OPERATOR_CONTENT_RESPONSIBLE__')
    expect(fieldToken('name')).toBe('__GOVUE_OPERATOR_NAME__')
  })
})
