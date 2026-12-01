// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

/**
 * The client configuration blocks of the MCP access component, see "The client
 * configuration example" in docs/concepts/mcp-access.md.
 *
 * Each block is data: a template with two named slots, `{endpoint}` and `{token}`.
 * `renderMcpClientBlock` fills the endpoint and writes the fixed token placeholder.
 * Nothing here takes a secret, and a block never holds one (decision 5). A client that
 * reads the token from an environment variable uses the form its documentation shows,
 * with a variable name as the placeholder, never a value.
 *
 * Only a client whose field names an official page confirms has a block. The sources
 * and the date they were read stand above each block. The blocks are assembled from
 * the documented field names, so they are not a byte for byte copy of a docs example.
 * Check a block against the page again before a change to it.
 */

/** The slot that `renderMcpClientBlock` replaces with the endpoint, unchanged. */
export const MCP_ENDPOINT_SLOT = '{endpoint}'

/** The slot that `renderMcpClientBlock` replaces with MCP_TOKEN_PLACEHOLDER. */
export const MCP_TOKEN_SLOT = '{token}'

/** The visible text that stands for the token. A user replaces it with the real token. */
export const MCP_TOKEN_PLACEHOLDER = '<your token>'

/**
 * The environment variable of a block that reads the token from the environment.
 * It is a name, never a value.
 */
export const MCP_TOKEN_VARIABLE = 'MCP_TOKEN'

/** How a block gets the token: written in place or from the environment. */
export type McpTokenSource = 'inline' | 'env'

/** The language of a block, for the display of the text. */
export type McpBlockLanguage = 'json' | 'toml' | 'shell'

export type McpClientBlockId = 'claude-code-cli' | 'claude-code-file' | 'vscode' | 'codex'

export interface McpClientBlock {
  /** A stable id, for a key and a test id. */
  readonly id: McpClientBlockId
  /** The product name. It is a name, so it is not translated. */
  readonly name: string
  /** Where the text goes: a command line or a file path. It is not translated either. */
  readonly target: string
  readonly language: McpBlockLanguage
  /** Where the token comes from, which decides how the block holds its placeholder. */
  readonly tokenSource: McpTokenSource
  /**
   * The text with the `{endpoint}` slot and, where the block shows the placeholder in
   * text, the `{token}` slot. An inline block and the comment line of the Codex block do.
   */
  readonly template: string
}

/**
 * Claude Code, command line.
 * Source: https://code.claude.com/docs/en/mcp, read 2026-12-01.
 * The page gives `claude mcp add --transport http <name> <url> --header "Name: Value"`.
 * The endpoint stands in single quotes, so `&`, `?`, `$` and a backtick stay literal.
 * Only a single quote inside the endpoint would end the quote early.
 */
const claudeCodeCli: McpClientBlock = {
  id: 'claude-code-cli',
  name: 'Claude Code',
  target: 'Command line',
  language: 'shell',
  tokenSource: 'inline',
  template: [
    "claude mcp add --transport http app-name '{endpoint}' \\",
    '  --header "Authorization: Bearer {token}"',
  ].join('\n'),
}

/**
 * Claude Code, project file.
 * Source: https://code.claude.com/docs/en/mcp, read 2026-12-01.
 * The page documents `.mcp.json` with `mcpServers`, and per server `type`, `url` and
 * `headers`. `type` is required for an entry with `url`. `${VAR}` expands in `headers`.
 */
const claudeCodeFile: McpClientBlock = {
  id: 'claude-code-file',
  name: 'Claude Code',
  target: '.mcp.json',
  language: 'json',
  tokenSource: 'env',
  template: [
    '{',
    '  "mcpServers": {',
    '    "app-name": {',
    '      "type": "http",',
    '      "url": "{endpoint}",',
    '      "headers": {',
    '        "Authorization": "Bearer ${' + MCP_TOKEN_VARIABLE + '}"',
    '      }',
    '    }',
    '  }',
    '}',
  ].join('\n'),
}

/**
 * Visual Studio Code, Copilot harness, portable format.
 * Source: https://code.visualstudio.com/docs/agents/reference/mcp-configuration, read 2026-12-01.
 * The page documents the portable `mcpServers` format for the Copilot harness in two
 * files, `.mcp.json` at the workspace root and `~/.copilot/mcp-config.json`. Both use a
 * top level `mcpServers` object with `type` (`http` for Streamable HTTP), `url` and
 * `headers`. `${NAME}` references work in header values, and input variables do not.
 * The page does not say that the editor managed client reads these files. It labels the
 * `servers` format of `.vscode/mcp.json` as the deprecated local harness.
 */
const vscode: McpClientBlock = {
  id: 'vscode',
  name: 'Visual Studio Code (Copilot)',
  target: '~/.copilot/mcp-config.json',
  language: 'json',
  tokenSource: 'env',
  template: [
    '{',
    '  "mcpServers": {',
    '    "app-name": {',
    '      "type": "http",',
    '      "url": "{endpoint}",',
    '      "headers": {',
    '        "Authorization": "Bearer ${' + MCP_TOKEN_VARIABLE + '}"',
    '      }',
    '    }',
    '  }',
    '}',
  ].join('\n'),
}

/**
 * Codex CLI.
 * Source: https://developers.openai.com/codex/mcp, which redirects to
 * https://learn.chatgpt.com/docs/extend/mcp?surface=cli, read 2026-12-01.
 * The page documents `[mcp_servers.<name>]` with `url`, and `bearer_token_env_var`, the
 * name of the environment variable whose value Codex sends as a bearer token.
 */
const codex: McpClientBlock = {
  id: 'codex',
  name: 'Codex CLI',
  target: '~/.codex/config.toml',
  language: 'toml',
  tokenSource: 'env',
  template: [
    '# Set ' + MCP_TOKEN_VARIABLE + '="{token}" in the environment before you start Codex.',
    '[mcp_servers.app-name]',
    'url = "{endpoint}"',
    'bearer_token_env_var = "' + MCP_TOKEN_VARIABLE + '"',
  ].join('\n'),
}

/** Every client block, in the order a page lists them. */
export const mcpClientBlocks: readonly McpClientBlock[] = [
  claudeCodeCli,
  claudeCodeFile,
  vscode,
  codex,
]

/**
 * renderMcpClientBlock fills the slots of a block in one pass. The endpoint goes in
 * unchanged, and a slot name inside the endpoint stays as it is. There is no argument
 * for a secret: the token slot always becomes MCP_TOKEN_PLACEHOLDER.
 */
export function renderMcpClientBlock(block: McpClientBlock, endpoint: string): string {
  return block.template.replace(/\{(endpoint|token)\}/g, (_slot, name: string) =>
    name === 'endpoint' ? endpoint : MCP_TOKEN_PLACEHOLDER,
  )
}
