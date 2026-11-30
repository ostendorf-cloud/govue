// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import userEvent from '@testing-library/user-event'
import { render, screen, waitFor, within } from '@testing-library/vue'
import { describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'

import {
  accountRefusal,
  FAKE_PASSWORD,
  FakeAccountServer,
} from '../../example/accountPageServerFake'
import {
  clientFor,
  inLanguage,
  LANGUAGES,
  MODES,
  ownColourClasses,
  pinMode,
  resetThemeBetweenTests,
  type Language,
} from '../../example/accountPageTestKit'
import { formatDue } from './accountPage'
import GovueDeleteForm from './GovueDeleteForm.vue'

resetThemeBetweenTests()

const NOW = Date.parse('2026-12-01T12:00:00Z')

function setup(
  options: {
    props?: Record<string, unknown>
    server?: FakeAccountServer
    language?: Language
  } = {},
) {
  const server = options.server ?? new FakeAccountServer({ now: () => NOW })
  const onUnauthenticated = vi.fn()
  const client = clientFor(server, { onUnauthenticated })
  const view = render(GovueDeleteForm, {
    props: { client, ...options.props },
    ...inLanguage(options.language ?? 'en'),
  })
  return { server, onUnauthenticated, ...view }
}

const SUBMIT = { name: 'Delete account' }

/** Types the password, presses the button and waits for the question. */
async function ask(user: ReturnType<typeof userEvent.setup>, password = FAKE_PASSWORD) {
  await user.type(screen.getByLabelText(/^Current password/), password)
  await user.click(screen.getByRole('button', SUBMIT))
  await nextTick()
  return screen.findByRole('dialog')
}

describe('GovueDeleteForm', () => {
  it('names the form, asks for the password and warns before it', () => {
    setup()

    expect(screen.getByRole('heading', { level: 2, name: 'Delete account' })).toBeVisible()
    expect(screen.getByRole('form', { name: 'Delete account' })).toBeVisible()
    expect(screen.getByLabelText(/^Current password/)).toHaveAttribute('type', 'password')
    expect(screen.getByText(/removed after a grace period/)).toBeVisible()
    expect(screen.getByRole('button', SUBMIT)).toHaveAttribute('type', 'submit')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('is hidden by enabled false', () => {
    setup({ props: { enabled: false } })

    expect(screen.queryByRole('form')).not.toBeInTheDocument()
    expect(screen.queryByRole('heading')).not.toBeInTheDocument()
  })

  it('asks for the password before it asks the question', async () => {
    const user = userEvent.setup()
    const { server } = setup()

    await user.click(screen.getByRole('button', SUBMIT))
    await nextTick()

    expect(screen.getByText('Please fill in this field.')).toBeVisible()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(server.requests).toHaveLength(0)
  })

  it('names the consequence, the period and the login, and sends nothing before the confirm', async () => {
    const user = userEvent.setup()
    const { server } = setup({ props: { login: 'alice@example.com' } })

    const dialog = await ask(user)

    expect(dialog).toHaveAccessibleName('Delete this account?')
    expect(dialog).toHaveAccessibleDescription(/All sessions end now\. After 7 days the account/)
    expect(dialog).toHaveAccessibleDescription(/removed for good/)
    expect(within(dialog).getByText('alice@example.com')).toBeVisible()
    expect(server.requests).toHaveLength(0)
  })

  it('names the account without a login, and a period of one day', async () => {
    const user = userEvent.setup()
    setup({ props: { graceDays: 1 } })

    const dialog = await ask(user)

    expect(within(dialog).getByText('This account')).toBeVisible()
    expect(dialog).toHaveAccessibleDescription(/After one day the account/)
  })

  it('sends nothing when the question is cancelled', async () => {
    const user = userEvent.setup()
    const { server } = setup()

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(server.requests).toHaveLength(0)
    expect(screen.getByRole('form', { name: 'Delete account' })).toBeVisible()
  })

  it('posts the password after the confirm, emits queued and names the due time', async () => {
    const user = userEvent.setup()
    const { server, emitted } = setup()

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Delete account' }))

    const status = await screen.findByRole('status')
    expect(server.requests).toHaveLength(1)
    expect(server.requests[0]).toMatchObject({
      method: 'POST',
      url: '/api/v1/account/delete',
      body: { current_password: FAKE_PASSWORD },
    })
    const due = formatDue(server.deletionDue ?? '', 'en')
    expect(due).toMatch(/2026/)
    expect(status).toHaveTextContent(`will be removed on ${due}.`)
    expect(emitted().queued).toEqual([[{ due: server.deletionDue, sessions_ended: true }]])
    expect(screen.queryByLabelText(/^Current password/)).not.toBeInTheDocument()
  })

  it('names no date when the answer carries none that parses', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() => new Response(JSON.stringify({ due: 'soon', sessions_ended: true })))

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Delete account' }))

    expect(await screen.findByRole('status')).toHaveTextContent(
      'The account is queued for deletion. All sessions have ended.',
    )
  })

  it('uses the path override', async () => {
    const user = userEvent.setup()
    const { server } = setup({
      props: { path: '/profile/remove' },
      server: new FakeAccountServer({ paths: { delete: '/profile/remove' } }),
    })

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Delete account' }))

    await screen.findByRole('status')
    expect(server.requests[0].url).toBe('/api/v1/profile/remove')
  })

  it('puts a wrong password on its field and closes the question', async () => {
    const user = userEvent.setup()
    const { emitted } = setup()

    const dialog = await ask(user, 'wrong wrong wrong')
    await user.click(within(dialog).getByRole('button', { name: 'Delete account' }))

    expect(await screen.findByText('The current password is not correct.')).toBeVisible()
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(screen.getByLabelText(/^Current password/)).toHaveAttribute('aria-invalid', 'true')
    expect(emitted().queued).toBeUndefined()
  })

  it('answers a lost session, and a repeat after the deletion, with its text', async () => {
    const user = userEvent.setup()
    const server = new FakeAccountServer({ now: () => NOW })
    server.signedIn = false
    const { onUnauthenticated } = setup({ server })

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Delete account' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('Your session has ended.')
    expect(onUnauthenticated).toHaveBeenCalledTimes(1)
  })

  it('names the wait of a 429', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() =>
      accountRefusal(429, 'too_many_requests', 'x', undefined, { 'Retry-After': '600' }),
    )

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Delete account' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Too many attempts. Please try again in about 10 minutes.',
    )
  })

  it('shows a catalogue text for a failure and asks again on the same button', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() => accountRefusal(500, 'internal'))

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Delete account' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Something went wrong.')
    expect(screen.queryByText(/English server text/)).not.toBeInTheDocument()

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    await user.click(screen.getByRole('button', SUBMIT))
    await nextTick()
    const again = await screen.findByRole('dialog')
    await user.click(within(again).getByRole('button', { name: 'Delete account' }))

    expect(await screen.findByRole('status')).toBeVisible()
    expect(server.requests).toHaveLength(2)
  })

  it('locks the field and the button with disabled', () => {
    setup({ props: { disabled: true } })

    expect(screen.getByLabelText(/^Current password/)).toBeDisabled()
    expect(screen.getByRole('button', SUBMIT)).toBeDisabled()
  })

  it.each([
    ['de', 'Dein', 'Konto löschen'],
    ['de-formal', 'Ihr', 'Konto löschen'],
  ] as const)('speaks %s', async (language, _pronoun, submit) => {
    const user = userEvent.setup()
    setup({ language, props: { graceDays: 14 } })

    expect(screen.getByRole('form', { name: submit })).toBeVisible()
    await user.type(screen.getByLabelText(/^Aktuelles Passwort/), FAKE_PASSWORD)
    await user.click(screen.getByRole('button', { name: submit }))
    await nextTick()

    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveAccessibleName('Dieses Konto löschen?')
    expect(dialog).toHaveAccessibleDescription(/Nach 14 Tagen werden das Konto/)
    await user.click(within(dialog).getByRole('button', { name: submit }))

    expect(await screen.findByRole('status')).toHaveTextContent(
      'Das Konto ist zur Löschung vorgemerkt und wird am',
    )
  })

  it('says one day in German too', async () => {
    const user = userEvent.setup()
    setup({ language: 'de', props: { graceDays: 1 } })

    await user.type(screen.getByLabelText(/^Aktuelles Passwort/), FAKE_PASSWORD)
    await user.click(screen.getByRole('button', { name: 'Konto löschen' }))
    await nextTick()

    expect(await screen.findByRole('dialog')).toHaveAccessibleDescription(/Nach einem Tag werden/)
  })

  it.each(LANGUAGES)('has no text of its own in %s', (language) => {
    setup({ language })

    expect(document.body.textContent).not.toMatch(/govue\./)
  })

  it.each(MODES)('names no colour of its own in %s mode, dialog included', async (mode) => {
    const user = userEvent.setup()
    pinMode(mode)
    setup()

    await waitFor(() => expect(document.documentElement.dataset.mode).toBe(mode))
    await ask(user)

    // The dialog is portalled out of the card, so the whole body is searched.
    expect(ownColourClasses(document.body)).toEqual([])
  })
})
