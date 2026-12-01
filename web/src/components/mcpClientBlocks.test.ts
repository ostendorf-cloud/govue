// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest'

import {
  MCP_ENDPOINT_SLOT,
  MCP_TOKEN_PLACEHOLDER,
  MCP_TOKEN_SLOT,
  MCP_TOKEN_VARIABLE,
  mcpClientBlocks,
  renderMcpClientBlock,
} from './mcpClientBlocks'
import type { McpClientBlock } from './mcpClientBlocks'

const endpoint = 'https://app.example/mcp'

/** A long run of base64 or hex alphabet characters, the shape of a random secret. */
const longRandomRun = /[A-Za-z0-9_+/=-]{32,}/

/** The prefixes of well known token formats, followed by the body of a token. */
const knownPrefix =
  /\b(?:gh[pousr]_|github_pat_|glpat-|sk-|sk_live_|xox[abprs]-|npm_|AKIA|AIza|eyJ)[A-Za-z0-9_-]{8,}/

/** A bearer value that is neither the placeholder nor a variable reference. */
const bearerValue = /Bearer\s+(?!<your token>|\$\{)\S+/

/** tokenShapes names every token shaped string in a text. */
function tokenShapes(text: string): string[] {
  const found: string[] = []
  if (longRandomRun.test(text)) found.push('long random run')
  if (knownPrefix.test(text)) found.push('known token prefix')
  if (bearerValue.test(text)) found.push('bearer value')
  return found
}

/** blockProblems is the whole contract of one rendered block, as a list of failures. */
function blockProblems(block: McpClientBlock, rendered: string): string[] {
  const problems: string[] = []
  const parts = rendered.split(endpoint)
  if (parts.length < 2) problems.push('endpoint missing')
  if (/https?:\/\//.test(parts.join(''))) {
    problems.push('another host is written in')
  }
  if (rendered.includes(MCP_ENDPOINT_SLOT) || rendered.includes(MCP_TOKEN_SLOT)) {
    problems.push('slot left open')
  }
  if (block.tokenSource === 'inline' && !rendered.includes(MCP_TOKEN_PLACEHOLDER)) {
    problems.push('token placeholder missing')
  }
  if (block.tokenSource === 'env' && !rendered.includes(MCP_TOKEN_VARIABLE)) {
    problems.push('token variable missing')
  }
  for (const shape of tokenShapes(rendered)) problems.push(shape)
  return problems
}

describe('mcpClientBlocks', () => {
  it('lists the confirmed clients once each', () => {
    const ids = mcpClientBlocks.map((block) => block.id)

    expect(ids).toEqual(['claude-code-cli', 'claude-code-file', 'vscode', 'codex'])
    expect(new Set(ids).size).toBe(ids.length)
  })

  it.each(mcpClientBlocks.map((block) => [block.id, block] as const))(
    '%s holds the endpoint and a placeholder, never a token',
    (_id, block) => {
      expect(blockProblems(block, renderMcpClientBlock(block, endpoint))).toEqual([])
    },
  )

  it.each(mcpClientBlocks.map((block) => [block.id, block] as const))(
    '%s names the endpoint through the slot only',
    (_id, block) => {
      expect(block.template).toContain(MCP_ENDPOINT_SLOT)
      expect(block.template.split(MCP_ENDPOINT_SLOT).join('')).not.toMatch(/https?:\/\//)
    },
  )

  it('uses no editor input variable, which a portable file does not support', () => {
    for (const block of mcpClientBlocks) {
      expect(block.template).not.toContain('${input:')
    }
  })

  it('keeps an endpoint with replacement patterns and slot names unchanged', () => {
    const awkward = 'https://app.example/mcp?a=$&b=$1&c={token}&d={endpoint}'

    for (const block of mcpClientBlocks) {
      const rendered = renderMcpClientBlock(block, awkward)

      const copies = rendered.split(awkward).length - 1

      expect(copies).toBeGreaterThan(0)
      expect(copies).toBe(block.template.split(MCP_ENDPOINT_SLOT).length - 1)
    }
  })

  it('quotes the endpoint of the command line block, so a query stays one word', () => {
    const block = mcpClientBlocks.find((candidate) => candidate.id === 'claude-code-cli')
    if (block === undefined) throw new Error('no command line block')
    const query = 'https://app.example/mcp?a=1&b=2'
    const quoted = ["'", query, "'"].join('')

    const rendered = renderMcpClientBlock(block, query)

    expect(rendered.split(quoted).length).toBe(2)
    expect(rendered.split(query).length).toBe(2)
  })

  it('writes the token placeholder for the token slot and takes no secret', () => {
    const inline = mcpClientBlocks.filter((block) => block.tokenSource === 'inline')

    expect(inline.length).toBeGreaterThan(0)
    for (const block of inline) {
      expect(renderMcpClientBlock(block, endpoint)).toContain(`Bearer ${MCP_TOKEN_PLACEHOLDER}`)
    }
    expect(renderMcpClientBlock.length).toBe(2)
  })
})

describe('the token check', () => {
  // The secrets are built at run time, so no token shaped text sits in the source.
  const planted = {
    'long random run': 'a1B2c3D4'.repeat(5),
    'known token prefix': 'ghp' + '_' + 'a1B2c3D4e5',
    'bearer value': 'Bearer ' + 'abc.def',
  }

  it.each(Object.entries(planted))('catches a planted %s', (shape, secret) => {
    expect(tokenShapes(`header: ${secret}`)).toContain(shape)
  })

  it('catches a token planted in a rendered block', () => {
    const block = mcpClientBlocks.find((candidate) => candidate.tokenSource === 'inline')
    if (block === undefined) throw new Error('no block with an inline token')
    const leaked = renderMcpClientBlock(block, endpoint).replace(
      MCP_TOKEN_PLACEHOLDER,
      'ghp' + '_' + 'a1B2c3D4e5F6g7H8'.repeat(2),
    )

    expect(blockProblems(block, leaked)).toContain('known token prefix')
    expect(blockProblems(block, leaked)).toContain('token placeholder missing')
  })

  it('accepts the placeholder and the variable references', () => {
    expect(tokenShapes('Bearer <your token>')).toEqual([])
    expect(tokenShapes('Bearer ${MCP_TOKEN}')).toEqual([])
  })
})

describe('the endpoint check', () => {
  it.each(mcpClientBlocks.map((block) => [block.id, block] as const))(
    '%s fails when the endpoint slot is replaced by a hard coded host',
    (_id, block) => {
      const mutated: McpClientBlock = {
        ...block,
        template: block.template.replace(MCP_ENDPOINT_SLOT, 'https://hard-coded.example/mcp'),
      }
      const problems = blockProblems(mutated, renderMcpClientBlock(mutated, endpoint))

      expect(problems).toContain('endpoint missing')
      expect(problems).toContain('another host is written in')
    },
  )
})
