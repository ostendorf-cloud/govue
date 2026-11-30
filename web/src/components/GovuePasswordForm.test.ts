// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import userEvent from '@testing-library/user-event'
import { render, screen, waitFor } from '@testing-library/vue'
import { describe, expect, it, vi } from 'vitest'

import {
  accountRefusal,
  FAKE_NEW_PASSWORD,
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
import GovuePasswordForm from './GovuePasswordForm.vue'

resetThemeBetweenTests()

function setup(
  options: {
    props?: Record<string, unknown>
    server?: FakeAccountServer
    language?: Language
  } = {},
) {
  const server = options.server ?? new FakeAccountServer()
  const onUnauthenticated = vi.fn()
  const client = clientFor(server, { onUnauthenticated })
  const view = render(GovuePasswordForm, {
    props: { client, ...options.props },
    ...inLanguage(options.language ?? 'en'),
  })
  return { server, onUnauthenticated, ...view }
}

async function fill(
  user: ReturnType<typeof userEvent.setup>,
  current = FAKE_PASSWORD,
  next = FAKE_NEW_PASSWORD,
) {
  await user.type(screen.getByLabelText(/^Current password/), current)
  await user.type(screen.getByLabelText(/^New password/), next)
}

describe('GovuePasswordForm', () => {
  it('names the form, labels both fields and hints the length', () => {
    setup()

    expect(screen.getByRole('heading', { level: 2, name: 'Change password' })).toBeVisible()
    expect(screen.getByRole('form', { name: 'Change password' })).toBeVisible()
    expect(screen.getByLabelText(/^Current password/)).toHaveAttribute(
      'autocomplete',
      'current-password',
    )
    expect(screen.getByLabelText(/^New password/)).toHaveAttribute('autocomplete', 'new-password')
    expect(screen.getByLabelText(/^New password/)).toHaveAccessibleDescription(
      /At least 12 characters/,
    )
    expect(screen.getByRole('button', { name: 'Change password' })).toHaveAttribute(
      'type',
      'submit',
    )
  })

  it('takes the heading level of the page', () => {
    setup({ props: { headingLevel: 3 } })

    expect(screen.getByRole('heading', { level: 3, name: 'Change password' })).toBeVisible()
  })

  it('is hidden by enabled false', () => {
    setup({ props: { enabled: false } })

    expect(screen.queryByRole('form')).not.toBeInTheDocument()
    expect(screen.queryByRole('heading')).not.toBeInTheDocument()
  })

  it('asks for both fields and for the length before it sends anything', async () => {
    const user = userEvent.setup()
    const { server } = setup()

    await user.click(screen.getByRole('button', { name: 'Change password' }))
    expect(screen.getAllByText('Please fill in this field.')).toHaveLength(2)

    await user.type(screen.getByLabelText(/^Current password/), FAKE_PASSWORD)
    await user.type(screen.getByLabelText(/^New password/), 'short')
    await user.click(screen.getByRole('button', { name: 'Change password' }))

    expect(screen.getByText('The password needs at least 12 characters.')).toBeVisible()
    expect(screen.getByLabelText(/^New password/)).toHaveAttribute('aria-invalid', 'true')
    expect(server.requests).toHaveLength(0)
  })

  it('posts both passwords to the route and emits changed, with no session started', async () => {
    const user = userEvent.setup()
    const { server, emitted } = setup()

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Change password' }))

    expect(await screen.findByRole('status')).toHaveTextContent(
      'Your password is changed. Every session has ended. Please log in again.',
    )
    expect(server.requests).toHaveLength(1)
    expect(server.requests[0]).toMatchObject({
      method: 'POST',
      url: '/api/v1/account/password',
      body: { current_password: FAKE_PASSWORD, new_password: FAKE_NEW_PASSWORD },
    })
    expect(emitted().changed).toEqual([[{ password_changed: true, sessions_ended: true }]])
    // The form is gone, so neither password is left in the page.
    expect(screen.queryByLabelText(/^New password/)).not.toBeInTheDocument()
    expect(document.body.innerHTML).not.toContain(FAKE_NEW_PASSWORD)
  })

  it('says so when a session could not be ended', async () => {
    const user = userEvent.setup()
    setup({ server: new FakeAccountServer({ sessionsEnded: false }) })

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Change password' }))

    expect(await screen.findByRole('status')).toHaveTextContent(
      'but not every session could be ended',
    )
  })

  it('uses the path override', async () => {
    const user = userEvent.setup()
    const { server } = setup({
      props: { path: '/profile/pw' },
      server: new FakeAccountServer({ paths: { password: '/profile/pw' } }),
    })

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Change password' }))

    await screen.findByRole('status')
    expect(server.requests[0].url).toBe('/api/v1/profile/pw')
  })

  it('puts a wrong current password on its field and keeps what was typed', async () => {
    const user = userEvent.setup()
    const { emitted } = setup()

    await fill(user, 'not the password at all')
    await user.click(screen.getByRole('button', { name: 'Change password' }))

    expect(await screen.findByText('The current password is not correct.')).toBeVisible()
    expect(screen.getByLabelText(/^Current password/)).toHaveAttribute('aria-invalid', 'true')
    expect(screen.queryByText(/English server text/)).not.toBeInTheDocument()
    expect(emitted().changed).toBeUndefined()
  })

  it('puts a field detail of the server on the new password', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() =>
      accountRefusal(400, 'invalid_argument', 'An English server text.', {
        new_password: 'too_long',
      }),
    )

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Change password' }))

    expect(await screen.findByText('The password is too long.')).toBeVisible()
  })

  it('answers a lost session with its text and tells the client', async () => {
    const user = userEvent.setup()
    const server = new FakeAccountServer()
    server.signedIn = false
    const { onUnauthenticated } = setup({ server })

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Change password' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('Your session has ended.')
    expect(onUnauthenticated).toHaveBeenCalledTimes(1)
  })

  it.each([
    [409, 'stale', 'The account changed while the request ran.'],
    [500, 'password_change_unknown', 'The change may not have gone through.'],
    [503, 'unavailable', 'The server is busy.'],
    [418, 'something_new', 'Something went wrong.'],
  ])('shows a catalogue text for %s %s, never the server text', async (status, code, text) => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() => accountRefusal(status, code))

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Change password' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(text)
    expect(screen.queryByText(/English server text/)).not.toBeInTheDocument()
  })

  it('names the wait of a 429 from Retry-After', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() =>
      accountRefusal(429, 'too_many_requests', 'x', undefined, { 'Retry-After': '300' }),
    )

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Change password' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Too many attempts. Please try again in about 5 minutes.',
    )
  })

  it('retries with the same form after a failure', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() => accountRefusal(503, 'unavailable'))

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Change password' }))
    await screen.findByRole('alert')
    await user.click(screen.getByRole('button', { name: 'Change password' }))

    expect(await screen.findByRole('status')).toBeVisible()
    expect(server.requests).toHaveLength(2)
  })

  it('locks the fields and the button with disabled', () => {
    setup({ props: { disabled: true } })

    expect(screen.getByLabelText(/^Current password/)).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Change password' })).toBeDisabled()
  })

  it.each([
    ['de', 'Passwort ändern', 'Dein Passwort wurde geändert'],
    ['de-formal', 'Passwort ändern', 'Ihr Passwort wurde geändert'],
  ] as const)('speaks %s', async (language, title, done) => {
    const user = userEvent.setup()
    setup({ language })

    expect(screen.getByRole('form', { name: title })).toBeVisible()
    await user.type(screen.getByLabelText(/^Aktuelles Passwort/), FAKE_PASSWORD)
    await user.type(screen.getByLabelText(/^Neues Passwort/), FAKE_NEW_PASSWORD)
    await user.click(screen.getByRole('button', { name: title }))

    expect(await screen.findByRole('status')).toHaveTextContent(done)
  })

  it('shows a German wrong password text', async () => {
    const user = userEvent.setup()
    setup({ language: 'de' })

    await user.type(screen.getByLabelText(/^Aktuelles Passwort/), 'wrong wrong wrong')
    await user.type(screen.getByLabelText(/^Neues Passwort/), FAKE_NEW_PASSWORD)
    await user.click(screen.getByRole('button', { name: 'Passwort ändern' }))

    expect(await screen.findByText(/Das aktuelle Passwort ist nicht korrekt/)).toBeVisible()
  })

  it.each(LANGUAGES)('has no text of its own in %s', (language) => {
    setup({ language })

    expect(document.body.textContent).not.toMatch(/govue\./)
  })

  it.each(MODES)('names no colour of its own in %s mode', async (mode) => {
    pinMode(mode)
    const { container } = setup()

    await waitFor(() => expect(document.documentElement.dataset.mode).toBe(mode))
    expect(screen.getByRole('form')).toBeVisible()
    expect(ownColourClasses(container)).toEqual([])
  })
})
