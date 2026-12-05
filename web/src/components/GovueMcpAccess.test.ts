// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import userEvent from '@testing-library/user-event'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'

import {
  inLanguage,
  LANGUAGES,
  MODES,
  ownColourClasses,
  pinMode,
  resetThemeBetweenTests,
  type Language,
  type Mode,
} from '../../example/accountPageTestKit'
import GovueMcpAccess from './GovueMcpAccess.vue'
import type { McpToken } from './mcpAccess'
import { MCP_TOKEN_PLACEHOLDER, MCP_TOKEN_VARIABLE } from './mcpClientBlocks'

resetThemeBetweenTests()

const NOW = Date.parse('2026-12-01T12:00:00Z')
const ENDPOINT = 'https://app.example/mcp?v=1&x=$y'
// A made up value that no real token has. Every check below looks for it.
const SECRET = 'test-secret-value-0f3a9c11d2e44b7f'

const ACTIVE: McpToken = {
  id: 'tok-active',
  name: 'Laptop',
  scope: 'read',
  created: '2026-11-20T12:00:00Z',
  expires: '2027-03-01T12:00:00Z',
}
const EXPIRED: McpToken = {
  id: 'tok-expired',
  name: 'Old CI',
  scope: 'read',
  created: '2026-08-01T12:00:00Z',
  expires: '2026-11-15T12:00:00Z',
}
const REVOKED: McpToken = {
  id: 'tok-revoked',
  name: 'Phone',
  scope: 'write',
  created: '2026-10-01T12:00:00Z',
  expires: '2027-01-01T12:00:00Z',
  revoked: '2026-11-25T12:00:00Z',
}

const BASE = {
  endpoint: ENDPOINT,
  tools: [{ name: 'list_wishes', description: 'Lists the wishes of a list.' }],
  scopes: [
    { name: 'read', label: 'Read', description: 'Read wishes.' },
    { name: 'write', label: 'Write', description: 'Change wishes.' },
  ],
  tokens: [] as McpToken[],
  maxTokens: 10,
  lifetimes: [7, 30, 90],
}

/** Every text the matrix checks, in each language, written out. */
const TEXTS: Record<Language, Record<string, string>> = {
  en: {
    title: 'MCP access',
    empty: 'No token yet.',
    active: 'Active',
    expired: 'Expired',
    revoked: 'Revoked',
    limit: 'You have reached the limit of 1 tokens. Revoke one to create another.',
    mintBusy: 'Creating the token',
    revokeBusy: 'Revoking the token',
    failed: 'The request failed. Try again.',
    rateLimited: 'Too many requests. Wait a moment and try again.',
    tokenLimit:
      'The token was not created. You hold 10 tokens that are not revoked, expired ones included. Revoke one and try again.',
    secretTitle: 'Your new token',
    secretWarning: 'Copy it now. It is shown once and cannot be read again.',
    secretCopy: 'Copy token',
    secretCopied: 'Token copied',
    secretDone: 'I have copied it',
    copyFailed: 'Copying failed. Select the text and copy it by hand.',
    endpointCopy: 'Copy endpoint',
    endpointCopied: 'Endpoint copied',
    connectCopy: 'Copy configuration',
    connectCopied: 'Configuration copied',
    revoke: 'Revoke',
    dialogTitle: 'Revoke this token?',
    dialogConfirm: 'Revoke token',
    mintSubmit: 'Create token',
    mintTitle: 'Create a token',
  },
  de: {
    title: 'MCP-Zugang',
    empty: 'Noch kein Token.',
    active: 'Aktiv',
    expired: 'Abgelaufen',
    revoked: 'Widerrufen',
    limit:
      'Du hast das Limit von 1 Tokens erreicht. Widerrufe eines, um ein weiteres zu erstellen.',
    mintBusy: 'Das Token wird erstellt',
    revokeBusy: 'Das Token wird widerrufen',
    failed: 'Die Anfrage ist fehlgeschlagen. Versuche es erneut.',
    rateLimited: 'Zu viele Anfragen. Warte einen Moment und versuche es erneut.',
    tokenLimit:
      'Das Token wurde nicht erstellt. Du hast 10 Tokens, die nicht widerrufen sind, abgelaufene eingeschlossen. Widerrufe eines und versuche es erneut.',
    secretTitle: 'Dein neues Token',
    secretWarning:
      'Kopiere es jetzt. Es wird nur einmal angezeigt und lässt sich nicht erneut abrufen.',
    secretCopy: 'Token kopieren',
    secretCopied: 'Token kopiert',
    secretDone: 'Ich habe es kopiert',
    copyFailed: 'Das Kopieren ist fehlgeschlagen. Markiere den Text und kopiere ihn von Hand.',
    endpointCopy: 'Endpunkt kopieren',
    endpointCopied: 'Endpunkt kopiert',
    connectCopy: 'Konfiguration kopieren',
    connectCopied: 'Konfiguration kopiert',
    revoke: 'Widerrufen',
    dialogTitle: 'Dieses Token widerrufen?',
    dialogConfirm: 'Token widerrufen',
    mintSubmit: 'Token erstellen',
    mintTitle: 'Token erstellen',
  },
  'de-formal': {
    title: 'MCP-Zugang',
    empty: 'Noch kein Token.',
    active: 'Aktiv',
    expired: 'Abgelaufen',
    revoked: 'Widerrufen',
    limit:
      'Sie haben das Limit von 1 Tokens erreicht. Widerrufen Sie eines, um ein weiteres zu erstellen.',
    mintBusy: 'Das Token wird erstellt',
    revokeBusy: 'Das Token wird widerrufen',
    failed: 'Die Anfrage ist fehlgeschlagen. Versuchen Sie es erneut.',
    rateLimited: 'Zu viele Anfragen. Warten Sie einen Moment und versuchen Sie es erneut.',
    tokenLimit:
      'Das Token wurde nicht erstellt. Sie haben 10 Tokens, die nicht widerrufen sind, abgelaufene eingeschlossen. Widerrufen Sie eines und versuchen Sie es erneut.',
    secretTitle: 'Ihr neues Token',
    secretWarning:
      'Kopieren Sie es jetzt. Es wird nur einmal angezeigt und lässt sich nicht erneut abrufen.',
    secretCopy: 'Token kopieren',
    secretCopied: 'Token kopiert',
    secretDone: 'Ich habe es kopiert',
    copyFailed:
      'Das Kopieren ist fehlgeschlagen. Markieren Sie den Text und kopieren Sie ihn von Hand.',
    endpointCopy: 'Endpunkt kopieren',
    endpointCopied: 'Endpunkt kopiert',
    connectCopy: 'Konfiguration kopieren',
    connectCopied: 'Konfiguration kopiert',
    revoke: 'Widerrufen',
    dialogTitle: 'Dieses Token widerrufen?',
    dialogConfirm: 'Token widerrufen',
    mintSubmit: 'Token erstellen',
    mintTitle: 'Token erstellen',
  },
}

/** The clipboard of the page. jsdom has none, so each test brings its own. */
function stubClipboard(writeText: (text: string) => Promise<void>) {
  Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } })
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW)
})

afterEach(() => {
  vi.useRealTimers()
  Reflect.deleteProperty(navigator, 'clipboard')
  vi.restoreAllMocks()
})

function setup(props: Record<string, unknown> = {}, language: Language = 'en') {
  const user = userEvent.setup()
  const view = render(GovueMcpAccess, {
    props: { ...BASE, ...props },
    ...inLanguage(language),
  })
  return { user, ...view }
}

/** Picks an option of a select the way a keyboard does. */
async function choose(trigger: HTMLElement, option: string | RegExp) {
  await fireEvent.keyDown(trigger, { key: 'ArrowDown' })
  const item = screen.getByRole('option', { name: option })
  item.focus()
  await fireEvent.keyDown(item, { key: 'Enter' })
  // The list closes a tick or two later, and while it is open the rest of the
  // page is hidden from the accessibility tree.
  await waitFor(() => expect(screen.queryByRole('option')).toBeNull())
}

type Setup = ReturnType<typeof setup>

interface State {
  name: string
  props: Record<string, unknown>
  /** What happens after the render, and what has to be seen then. */
  run: (context: Setup, text: Record<string, string>) => Promise<void> | void
}

/** The states the concept lists, each checked in every language and mode. */
const STATES: State[] = [
  {
    name: 'no tokens',
    props: {},
    run: ({ container }, text) => {
      expect(screen.getByRole('heading', { level: 2, name: text.title })).toBeVisible()
      expect(screen.getByText(text.empty)).toBeVisible()
      expect(within(container as HTMLElement).queryByText(text.active)).toBeNull()
      expect(screen.queryByRole('button', { name: text.revoke })).toBeNull()
    },
  },
  {
    name: 'some tokens',
    props: { tokens: [ACTIVE, EXPIRED, REVOKED] },
    run: (_context, text) => {
      expect(screen.getByText(text.active)).toBeVisible()
      expect(screen.getByText(text.expired)).toBeVisible()
      expect(screen.getByText(text.revoked, { selector: 'span' })).toBeVisible()
      // A token that is not revoked can be revoked, an expired one too. It still
      // holds a slot on the server.
      const revokes = screen.getAllByRole('button', { name: text.revoke })
      expect(revokes).toHaveLength(2)
      expect(revokes[0]).toHaveAccessibleDescription('Laptop')
      expect(revokes[1]).toHaveAccessibleDescription('Old CI')
      expect(screen.getByText('Laptop')).toBeVisible()
      expect(screen.queryByText(text.empty)).toBeNull()
    },
  },
  {
    name: 'an expired token',
    props: { tokens: [EXPIRED] },
    run: async ({ user, emitted }, text) => {
      expect(screen.getByText(text.expired)).toBeVisible()
      expect(screen.queryByText(text.active)).toBeNull()

      await user.click(screen.getByRole('button', { name: text.revoke }))
      await user.click(await screen.findByRole('button', { name: text.dialogConfirm }))
      expect(emitted().revoke).toEqual([['tok-expired']])
    },
  },
  {
    name: 'the limit reached',
    props: { tokens: [ACTIVE], maxTokens: 1, limitReached: true },
    run: (_context, text) => {
      expect(screen.getByText(text.limit)).toBeVisible()
      // The text replaces the form.
      expect(screen.queryByRole('button', { name: text.mintSubmit })).toBeNull()
    },
  },
  {
    name: 'a full list of expired tokens',
    props: { tokens: [EXPIRED, { ...EXPIRED, id: 'tok-expired-2' }], limitReached: true },
    run: (_context, text) => {
      // Every row is expired and can be revoked to free a slot.
      expect(screen.getAllByText(text.expired)).toHaveLength(2)
      expect(screen.getAllByRole('button', { name: text.revoke })).toHaveLength(2)
      expect(screen.queryByRole('button', { name: text.mintSubmit })).toBeNull()
    },
  },
  {
    name: 'a refused mint over the token limit',
    props: { tokens: [EXPIRED], problem: 'tokenLimit' },
    run: (_context, text) => {
      const alert = screen.getByRole('alert')
      expect(alert).toHaveTextContent(text.tokenLimit)
      // It shows under the form that raised it, and the form stays for a retry.
      expect(within(screen.getByRole('form', { name: text.mintTitle })).getByRole('alert')).toBe(
        alert,
      )
    },
  },
  {
    name: 'a mint in flight',
    props: { busy: 'mint' },
    run: (_context, text) => {
      expect(screen.getByText(text.mintBusy)).toBeVisible()
      expect(screen.getByRole('button', { name: text.mintSubmit })).toBeDisabled()
      expect(screen.getByRole('form', { name: text.mintTitle })).toHaveAttribute(
        'aria-busy',
        'true',
      )
    },
  },
  {
    name: 'a revoke in flight',
    props: { tokens: [ACTIVE], busy: 'revoke' },
    run: (_context, text) => {
      expect(screen.getByText(text.revokeBusy)).toBeVisible()
      expect(screen.getByRole('button', { name: text.revoke })).toBeDisabled()
    },
  },
  {
    name: 'a failed mint',
    props: { problem: 'failed' },
    run: (_context, text) => {
      const alert = screen.getByRole('alert')
      expect(alert).toHaveTextContent(text.failed)
      // It shows under the form that raised it.
      expect(within(screen.getByRole('form', { name: text.mintTitle })).getByRole('alert')).toBe(
        alert,
      )
    },
  },
  {
    name: 'a rate limited revoke',
    props: { tokens: [ACTIVE] },
    run: async ({ user, rerender }, text) => {
      await user.click(screen.getByRole('button', { name: text.revoke }))
      await user.click(await screen.findByRole('button', { name: text.dialogConfirm }))
      await rerender({ problem: 'rateLimited' })

      const alert = screen.getByRole('alert')
      expect(alert).toHaveTextContent(text.rateLimited)
      // Not under the mint form: the revoke raised it.
      expect(screen.getByRole('form', { name: text.mintTitle })).not.toContainElement(alert)
    },
  },
  {
    name: 'the revoke question',
    props: { tokens: [ACTIVE] },
    run: async ({ user, emitted }, text) => {
      await user.click(screen.getByRole('button', { name: text.revoke }))

      const dialog = await screen.findByRole('dialog')
      expect(within(dialog).getByText(text.dialogTitle)).toBeVisible()
      expect(within(dialog).getAllByText(/Laptop/).length).toBeGreaterThan(0)
      expect(emitted().revoke).toBeUndefined()

      await user.click(within(dialog).getByRole('button', { name: text.dialogConfirm }))
      expect(emitted().revoke).toEqual([['tok-active']])
    },
  },
  {
    name: 'the secret shown',
    props: { secret: SECRET },
    run: async (_context, text) => {
      const field = screen.getByLabelText(text.secretTitle)
      expect(field).toHaveValue(SECRET)
      expect(field).toHaveAttribute('readonly')
      expect(screen.getByText(text.secretWarning)).toBeVisible()
      // The focus goes to the secret.
      await waitFor(() => expect(field).toHaveFocus())
    },
  },
  {
    name: 'the secret copied',
    props: { secret: SECRET },
    run: async ({ user }, text) => {
      const writeText = vi.fn().mockResolvedValue(undefined)
      stubClipboard(writeText)
      await user.click(screen.getByRole('button', { name: text.secretCopy }))

      expect(await screen.findByText(text.secretCopied)).toBeVisible()
      expect(writeText).toHaveBeenCalledWith(SECRET)
    },
  },
  {
    name: 'a copy that failed',
    props: { secret: SECRET },
    run: async ({ user }, text) => {
      stubClipboard(vi.fn().mockRejectedValue(new Error('denied')))
      await user.click(screen.getByRole('button', { name: text.secretCopy }))

      expect(await screen.findByText(text.copyFailed)).toBeVisible()
      expect(screen.queryByText(text.secretCopied)).toBeNull()
      // The text stays selectable.
      expect(screen.getByLabelText(text.secretTitle)).toHaveValue(SECRET)
    },
  },
  {
    name: 'a copy with no clipboard at all',
    props: {},
    run: async ({ user }, text) => {
      // The user event setup brings a clipboard of its own. A page without one
      // is what this state needs.
      Object.defineProperty(navigator, 'clipboard', { configurable: true, value: undefined })
      await user.click(screen.getByRole('button', { name: text.endpointCopy }))

      expect(await screen.findByText(text.copyFailed)).toBeVisible()
    },
  },
  {
    name: 'the secret hidden',
    props: { secret: SECRET },
    run: async ({ user, emitted }, text) => {
      await user.click(screen.getByRole('button', { name: text.secretDone }))

      expect(emitted()['secret-hidden']).toEqual([[]])
      // The app has not dropped the prop yet. The page is clean anyway.
      expect(screen.queryByLabelText(text.secretTitle)).toBeNull()
      expect(document.body.innerHTML).not.toContain(SECRET)
    },
  },
  {
    name: 'the endpoint copied',
    props: {},
    run: async ({ user }, text) => {
      const writeText = vi.fn().mockResolvedValue(undefined)
      stubClipboard(writeText)
      await user.click(screen.getByRole('button', { name: text.endpointCopy }))

      expect(await screen.findByText(text.endpointCopied)).toBeVisible()
      expect(writeText).toHaveBeenCalledWith(ENDPOINT)
    },
  },
  {
    name: 'the configuration copied',
    props: {},
    run: async ({ user }, text) => {
      const writeText = vi.fn().mockResolvedValue(undefined)
      stubClipboard(writeText)
      await user.click(screen.getByRole('button', { name: text.connectCopy }))

      expect(await screen.findByText(text.connectCopied)).toBeVisible()
      const written = String(writeText.mock.calls[0]?.[0])
      expect(written).toContain(`'${ENDPOINT}'`)
      expect(written).toContain(MCP_TOKEN_PLACEHOLDER)
    },
  },
]

for (const language of LANGUAGES) {
  describe.each(MODES)(`GovueMcpAccess in ${language}, %s mode`, (mode: Mode) => {
    it.each(STATES)('shows $name', async (state) => {
      pinMode(mode)
      const context = setup(state.props, language)

      await state.run(context, TEXTS[language])

      expect(ownColourClasses(document.body)).toEqual([])
      if (language === 'de-formal') {
        expect(document.body.textContent).not.toMatch(
          /(^|[^\p{L}])(du|dein\p{L}*|dir|dich)(?=$|[^\p{L}])/iu,
        )
      }
    })
  })
}

describe('GovueMcpAccess', () => {
  it('shows the endpoint, the tools and the scopes of the app', () => {
    setup()

    expect(screen.getByLabelText('Endpoint')).toHaveValue(ENDPOINT)
    expect(screen.getByLabelText('Endpoint')).toHaveAttribute('readonly')
    expect(screen.getByRole('heading', { name: 'Tools' })).toBeVisible()
    expect(screen.getByText('list_wishes')).toBeVisible()
    expect(screen.getByText('Lists the wishes of a list.')).toBeVisible()
    expect(screen.getByRole('heading', { name: 'Scopes' })).toBeVisible()
    expect(screen.getByText('Change wishes.')).toBeVisible()
  })

  it('answers in English when no language layer is installed', () => {
    render(GovueMcpAccess, { props: BASE })

    expect(screen.getByRole('heading', { level: 2, name: 'MCP access' })).toBeVisible()
  })

  it('puts its headings one level below the title and stops at six', () => {
    const view = setup({ headingLevel: 3 })
    expect(screen.getByRole('heading', { level: 3, name: 'MCP access' })).toBeVisible()
    expect(screen.getByRole('heading', { level: 4, name: 'Tokens' })).toBeVisible()
    view.unmount()

    setup({ headingLevel: 6 })
    expect(screen.getByRole('heading', { level: 6, name: 'MCP access' })).toBeVisible()
    expect(screen.getByRole('heading', { level: 6, name: 'Tokens' })).toBeVisible()
  })

  it('names the dates of a token in the language of the page', () => {
    setup({ tokens: [ACTIVE] })
    expect(screen.getByText(/Created Nov 20, 2026/)).toBeVisible()
    expect(screen.getByText(/Expires Mar 1, 2027/)).toBeVisible()
  })

  it('names the dates in German', () => {
    setup({ tokens: [ACTIVE] }, 'de')
    expect(screen.getByText(/Erstellt am 20\.11\.2026/)).toBeVisible()
    expect(screen.getByText(/Läuft ab am 01\.03\.2027/)).toBeVisible()
  })

  it('names the token a revoke button belongs to', () => {
    setup({ tokens: [ACTIVE] })

    expect(screen.getByRole('button', { name: 'Revoke' })).toHaveAccessibleDescription('Laptop')
  })

  describe('a token that expires while the page is open', () => {
    const SOON: McpToken = { ...ACTIVE, id: 'tok-soon', expires: '2026-12-01T12:01:00Z' }

    beforeEach(() => {
      vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout'] })
      vi.setSystemTime(NOW)
    })

    it('turns expired, keeps its Revoke button and holds the limit as the app says', async () => {
      setup({ tokens: [SOON], maxTokens: 1, limitReached: true })
      expect(screen.getByText(/You have reached the limit/)).toBeVisible()
      expect(screen.getByText('Active')).toBeVisible()

      vi.advanceTimersByTime(61_000)
      await nextTick()

      // The expiry alone frees no slot: the server still counts the token.
      expect(screen.getByText(/You have reached the limit/)).toBeVisible()
      expect(screen.getByText('Expired')).toBeVisible()
      expect(screen.getByRole('button', { name: 'Revoke' })).toBeEnabled()
    })

    it('starts waiting for a token that arrives after the mount', async () => {
      const { rerender } = setup({ tokens: [], maxTokens: 1 })
      expect(vi.getTimerCount()).toBe(0)

      await rerender({ tokens: [SOON] })
      expect(screen.getByText('Active')).toBeVisible()
      vi.advanceTimersByTime(61_000)
      await nextTick()

      expect(screen.getByText('Expired')).toBeVisible()
      expect(screen.getByRole('button', { name: 'Revoke' })).toBeVisible()
    })

    it('starts no timer without a live token and leaves none behind', () => {
      const view = setup({ tokens: [EXPIRED, REVOKED] })
      expect(vi.getTimerCount()).toBe(0)
      view.unmount()

      const { unmount } = setup({ tokens: [SOON] })
      expect(vi.getTimerCount()).toBe(1)
      unmount()
      expect(vi.getTimerCount()).toBe(0)
    })
  })

  describe('the token limit', () => {
    it('makes no count of its own: the form stays until the app says the limit is reached', () => {
      setup({ tokens: [ACTIVE, ACTIVE, ACTIVE], maxTokens: 1 })

      expect(screen.getByRole('button', { name: 'Create token' })).toBeEnabled()
      expect(screen.queryByText(/You have reached the limit/)).toBeNull()
    })

    it('shows the limit text in place of the form when the app sets limitReached', () => {
      setup({ tokens: [EXPIRED], maxTokens: 1, limitReached: true })

      expect(screen.getByText(/You have reached the limit of 1 tokens/)).toBeVisible()
      expect(screen.queryByRole('button', { name: 'Create token' })).toBeNull()
    })

    it('words the 409 token_limit with the limit and keeps the form for a retry', () => {
      setup({ tokens: [EXPIRED], problem: 'tokenLimit' })

      expect(screen.getByRole('alert')).toHaveTextContent(/You hold 10 tokens that are not revoked/)
      expect(screen.getByRole('button', { name: 'Create token' })).toBeEnabled()
    })

    it('lets the app word the reason through the token-limit slot', () => {
      render(GovueMcpAccess, {
        props: { ...BASE, tokens: [EXPIRED], problem: 'tokenLimit' },
        slots: {
          'token-limit':
            '<template #token-limit="{ maxTokens }">Own reason {{ maxTokens }}</template>',
        },
        ...inLanguage('en'),
      })

      expect(screen.getByRole('alert')).toHaveTextContent('Own reason 10')
      expect(screen.queryByText(/You hold 10 tokens/)).toBeNull()
    })

    it('does not show the reason for another problem', () => {
      render(GovueMcpAccess, {
        props: { ...BASE, problem: 'failed' },
        slots: { 'token-limit': 'Own reason' },
        ...inLanguage('en'),
      })

      expect(screen.getByRole('alert')).toHaveTextContent('The request failed. Try again.')
      expect(screen.queryByText('Own reason')).toBeNull()
    })

    it('lets the owner revoke an expired token after the refusal', async () => {
      const { user, emitted } = setup({ tokens: [EXPIRED], problem: 'tokenLimit' })

      await user.click(screen.getByRole('button', { name: 'Revoke' }))
      await user.click(await screen.findByRole('button', { name: 'Revoke token' }))

      expect(emitted().revoke).toEqual([['tok-expired']])
    })
  })

  describe('mint', () => {
    it('sends the name, the scope and the middle lifetime', async () => {
      const { user, emitted } = setup()

      await user.type(screen.getByLabelText(/^Name/), '  Work laptop  ')
      await user.click(screen.getByRole('button', { name: 'Create token' }))

      expect(emitted().mint).toEqual([[{ name: 'Work laptop', scope: 'read', lifetime: 30 }]])
    })

    it('shows the default lifetime and sends a changed choice', async () => {
      const { user, emitted } = setup()

      expect(screen.getByRole('combobox', { name: 'Lifetime' })).toHaveTextContent('30 days')
      await user.type(screen.getByLabelText(/^Name/), 'CI')
      await choose(screen.getByRole('combobox', { name: 'Scope' }), 'Write')
      await choose(screen.getByRole('combobox', { name: 'Lifetime' }), '90 days')
      await user.click(screen.getByRole('button', { name: 'Create token' }))

      expect(emitted().mint).toEqual([[{ name: 'CI', scope: 'write', lifetime: 90 }]])
    })

    it('names one day in the singular', () => {
      setup({ lifetimes: [1] })

      expect(screen.getByRole('combobox', { name: 'Lifetime' })).toHaveTextContent('1 day')
    })

    it('asks for a name and sends nothing without one', async () => {
      const { user, emitted } = setup()

      await user.click(screen.getByRole('button', { name: 'Create token' }))

      expect(screen.getByText('Please fill in this field.')).toBeVisible()
      expect(emitted().mint).toBeUndefined()
    })

    it('drops the refusal once the person types a name', async () => {
      const { user } = setup()

      await user.click(screen.getByRole('button', { name: 'Create token' }))
      expect(screen.getByText('Please fill in this field.')).toBeVisible()
      await user.type(screen.getByLabelText(/^Name/), 'C')

      expect(screen.queryByText('Please fill in this field.')).toBeNull()
    })

    it('sends nothing while a call runs', () => {
      setup({ busy: 'mint' })

      expect(screen.getByLabelText(/^Name/)).toBeDisabled()
      expect(screen.getByRole('combobox', { name: 'Scope' })).toBeDisabled()
    })

    it('empties the name once the secret is there', async () => {
      const { user, rerender } = setup()

      await user.type(screen.getByLabelText(/^Name/), 'CI')
      await rerender({ secret: SECRET })

      expect(screen.getByLabelText(/^Name/)).toHaveValue('')
    })
  })

  describe('revoke', () => {
    it('sends nothing when the question is cancelled', async () => {
      const { user, emitted } = setup({ tokens: [ACTIVE] })

      await user.click(screen.getByRole('button', { name: 'Revoke' }))
      await user.click(await screen.findByRole('button', { name: 'Cancel' }))

      expect(emitted().revoke).toBeUndefined()
    })

    it('moves the focus back to the list when the call ends', async () => {
      const { rerender } = setup({ tokens: [ACTIVE], busy: 'revoke' })

      await rerender({ tokens: [], busy: undefined })

      await waitFor(() => expect(screen.getByRole('heading', { name: 'Tokens' })).toHaveFocus())
    })
  })

  describe('connect a client', () => {
    it('shows the command line block with the endpoint unchanged and a placeholder', () => {
      setup({ secret: SECRET })

      const block = screen.getByText(/claude mcp add/)
      expect(block.textContent).toContain(`'${ENDPOINT}'`)
      expect(block.textContent).toContain(MCP_TOKEN_PLACEHOLDER)
      expect(screen.queryByText(/MCP_TOKEN is/)).toBeNull()
    })

    it('names the environment variable of a block that reads it', async () => {
      const { user } = setup()

      await choose(screen.getByRole('combobox', { name: 'Client' }), /Codex/)

      expect(
        await screen.findByText(
          `This block reads the token from the environment variable ${MCP_TOKEN_VARIABLE}. Set it to your token.`,
        ),
      ).toBeVisible()
      expect(screen.getByText(/mcp_servers/).textContent).toContain(`url = "${ENDPOINT}"`)
      await user.click(screen.getByRole('button', { name: 'Copy configuration' }))
    })

    it('drops the copied status when another client is chosen', async () => {
      const { user } = setup()
      stubClipboard(vi.fn().mockResolvedValue(undefined))

      await user.click(screen.getByRole('button', { name: 'Copy configuration' }))
      expect(await screen.findByText('Configuration copied')).toBeVisible()
      await choose(screen.getByRole('combobox', { name: 'Client' }), /Codex/)

      expect(screen.queryByText('Configuration copied')).toBeNull()
    })

    it('drops the copied status of the endpoint and the block when the endpoint changes', async () => {
      const { user, rerender } = setup()
      stubClipboard(vi.fn().mockResolvedValue(undefined))

      await user.click(screen.getByRole('button', { name: 'Copy endpoint' }))
      await user.click(screen.getByRole('button', { name: 'Copy configuration' }))
      expect(await screen.findByText('Endpoint copied')).toBeVisible()
      expect(await screen.findByText('Configuration copied')).toBeVisible()
      await rerender({ endpoint: 'https://other.example/mcp' })

      expect(screen.queryByText('Endpoint copied')).toBeNull()
      expect(screen.queryByText('Configuration copied')).toBeNull()
    })

    it('never puts the secret into a block, shown or copied', async () => {
      const { user } = setup({ secret: SECRET })
      const writeText = vi.fn().mockResolvedValue(undefined)
      stubClipboard(writeText)

      await user.click(screen.getByRole('button', { name: 'Copy configuration' }))

      expect(String(writeText.mock.calls[0]?.[0])).not.toContain(SECRET)
      for (const block of screen.getAllByRole('code')) {
        expect(block.textContent).not.toContain(SECRET)
      }
    })
  })
})

describe('GovueMcpAccess secret rules', () => {
  /** What a mint does to the page: the person fills the form, the app sets the secret. */
  async function mint(language: Language = 'en') {
    const context = setup({}, language)
    await context.user.type(screen.getByLabelText(/^Name/), 'Laptop')
    await context.user.click(screen.getByRole('button', { name: TEXTS[language].mintSubmit }))
    await context.rerender({ secret: SECRET, busy: undefined })
    return context
  }

  /** Every place a secret could end up besides the field that shows it. */
  function elsewhere(): string {
    const storage: string[] = []
    for (const store of [localStorage, sessionStorage]) {
      for (let index = 0; index < store.length; index++) {
        const key = store.key(index) ?? ''
        storage.push(key, store.getItem(key) ?? '')
      }
    }
    return [
      location.href,
      document.title,
      JSON.stringify(history.state),
      ...storage,
      ...Array.from(document.querySelectorAll('[class], [id], [title], [aria-label]'), (element) =>
        [
          element.className,
          element.id,
          element.getAttribute('title'),
          element.getAttribute('aria-label'),
        ].join(' '),
      ),
    ].join('\n')
  }

  it('is in no URL, storage, router state, title or log after a mint', async () => {
    const logs = (['log', 'info', 'warn', 'error', 'debug'] as const).map((level) =>
      vi.spyOn(console, level).mockImplementation(() => undefined),
    )
    const before = location.href
    const context = await mint()

    expect(screen.getByLabelText('Your new token')).toHaveValue(SECRET)
    expect(location.href).toBe(before)
    expect(elsewhere()).not.toContain(SECRET)
    expect(localStorage.length).toBe(0)
    expect(sessionStorage.length).toBe(0)
    expect(JSON.stringify(context.emitted())).not.toContain(SECRET)
    for (const log of logs) {
      expect(JSON.stringify(log.mock.calls)).not.toContain(SECRET)
    }
  })

  it('shows once in the page and nowhere but the field', async () => {
    await mint()

    const html = document.body.innerHTML
    // The value of the field is a property, so no attribute carries it.
    expect(html).not.toContain(SECRET)
    expect(screen.getByLabelText('Your new token')).toHaveValue(SECRET)
  })

  it('leaves the component when it is hidden, before the app drops it', async () => {
    const { user, emitted, rerender } = await mint()

    await user.click(screen.getByRole('button', { name: 'I have copied it' }))

    expect(emitted()['secret-hidden']).toHaveLength(1)
    expect(screen.queryByLabelText('Your new token')).toBeNull()
    expect(screen.queryByDisplayValue(SECRET)).toBeNull()
    expect(document.body.textContent).not.toContain(SECRET)
    expect(elsewhere()).not.toContain(SECRET)

    // The app drops it. A later secret shows again.
    await rerender({ secret: '' })
    await rerender({ secret: `${SECRET}-next` })
    expect(screen.getByLabelText('Your new token')).toHaveValue(`${SECRET}-next`)
  })

  it('forgets that it was copied once it is hidden', async () => {
    const { user, rerender } = await mint()
    stubClipboard(vi.fn().mockResolvedValue(undefined))
    await user.click(screen.getByRole('button', { name: 'Copy token' }))
    expect(await screen.findByText('Token copied')).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'I have copied it' }))
    await rerender({ secret: '' })
    await rerender({ secret: `${SECRET}-next` })

    expect(screen.queryByText('Token copied')).toBeNull()
  })

  it('tells the app when the page ends with the secret still shown', async () => {
    const { emitted, unmount } = await mint()

    unmount()

    expect(emitted()['secret-hidden']).toHaveLength(1)
    expect(document.body.textContent).not.toContain(SECRET)
  })

  it('says nothing on an unmount when no secret was shown', () => {
    const { emitted, unmount } = setup()

    unmount()

    expect(emitted()['secret-hidden']).toBeUndefined()
  })

  it('holds no secret in the pinned example block, whatever the language', () => {
    for (const language of LANGUAGES) {
      const { unmount } = setup({ secret: SECRET }, language)
      const block = screen.getByText(/claude mcp add/)
      expect(block.textContent).toContain(MCP_TOKEN_PLACEHOLDER)
      expect(block.textContent).not.toContain(SECRET)
      unmount()
    }
  })
})
