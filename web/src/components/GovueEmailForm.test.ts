// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import userEvent from '@testing-library/user-event'
import { render, screen, waitFor } from '@testing-library/vue'
import { describe, expect, it, vi } from 'vitest'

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
import GovueEmailForm from './GovueEmailForm.vue'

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
  const view = render(GovueEmailForm, {
    props: { client, ...options.props },
    ...inLanguage(options.language ?? 'en'),
  })
  return { server, onUnauthenticated, ...view }
}

async function fill(user: ReturnType<typeof userEvent.setup>, address = 'bob@example.com') {
  await user.type(screen.getByLabelText(/^New email address/), address)
  await user.type(screen.getByLabelText(/^Current password/), FAKE_PASSWORD)
}

const SUBMIT = { name: 'Send confirmation link' }

describe('GovueEmailForm', () => {
  it('names the form and labels both fields', () => {
    setup()

    expect(screen.getByRole('heading', { level: 2, name: 'Change email address' })).toBeVisible()
    expect(screen.getByRole('form', { name: 'Change email address' })).toBeVisible()
    expect(screen.getByLabelText(/^New email address/)).toHaveAttribute('type', 'email')
    expect(screen.getByLabelText(/^Current password/)).toHaveAttribute('type', 'password')
    expect(screen.getByRole('button', SUBMIT)).toHaveAttribute('type', 'submit')
  })

  it('is hidden by enabled false', () => {
    setup({ props: { enabled: false } })

    expect(screen.queryByRole('form')).not.toBeInTheDocument()
  })

  it('asks for both fields before it sends anything', async () => {
    const user = userEvent.setup()
    const { server } = setup()

    await user.click(screen.getByRole('button', SUBMIT))

    expect(screen.getAllByText('Please fill in this field.')).toHaveLength(2)
    expect(server.requests).toHaveLength(0)
  })

  it('posts the address and the password, then says a link is on its way', async () => {
    const user = userEvent.setup()
    const { server, emitted } = setup()

    await fill(user)
    await user.click(screen.getByRole('button', SUBMIT))

    expect(await screen.findByRole('status')).toHaveTextContent(
      'If the address can be used, a link is on its way.',
    )
    expect(server.requests).toHaveLength(1)
    expect(server.requests[0]).toMatchObject({
      method: 'POST',
      url: '/api/v1/account/email',
      body: { current_password: FAKE_PASSWORD, new_email: 'bob@example.com' },
    })
    expect(emitted().requested).toHaveLength(1)
    // The password has no reason to stay in the page.
    expect(screen.getByLabelText(/^Current password/)).toHaveValue('')
    expect(screen.getByLabelText(/^New email address/)).toHaveValue('')
  })

  it('uses the path override', async () => {
    const user = userEvent.setup()
    const { server } = setup({
      props: { path: '/profile/mail' },
      server: new FakeAccountServer({ paths: { email: '/profile/mail' } }),
    })

    await fill(user)
    await user.click(screen.getByRole('button', SUBMIT))

    await screen.findByRole('status')
    expect(server.requests[0].url).toBe('/api/v1/profile/mail')
  })

  it('puts a wrong password on its field', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.password = 'another password entirely'

    await fill(user)
    await user.click(screen.getByRole('button', SUBMIT))

    expect(await screen.findByText('The current password is not correct.')).toBeVisible()
    expect(screen.getByLabelText(/^Current password/)).toHaveAttribute('aria-invalid', 'true')
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('puts an address the server refuses on its field', async () => {
    const user = userEvent.setup()
    setup()

    await fill(user, 'no-at-sign')
    await user.click(screen.getByRole('button', SUBMIT))

    expect(await screen.findByText('This email address is not valid.')).toBeVisible()
    expect(screen.getByLabelText(/^New email address/)).toHaveAttribute('aria-invalid', 'true')
  })

  it('answers a lost session with its text and tells the client', async () => {
    const user = userEvent.setup()
    const server = new FakeAccountServer()
    server.signedIn = false
    const { onUnauthenticated } = setup({ server })

    await fill(user)
    await user.click(screen.getByRole('button', SUBMIT))

    expect(await screen.findByRole('alert')).toHaveTextContent('Your session has ended.')
    expect(onUnauthenticated).toHaveBeenCalledTimes(1)
  })

  it('names the wait of a 429 and never shows the server text', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() =>
      accountRefusal(429, 'too_many_requests', 'x', undefined, { 'Retry-After': '60' }),
    )

    await fill(user)
    await user.click(screen.getByRole('button', SUBMIT))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Too many attempts. Please try again in about a minute.',
    )
  })

  it('shows a refused request as a catalogue text, then retries', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() => accountRefusal(403, 'permission_denied'))

    await fill(user)
    await user.click(screen.getByRole('button', SUBMIT))
    expect(await screen.findByRole('alert')).toHaveTextContent('The request was refused.')

    await user.click(screen.getByRole('button', SUBMIT))
    expect(await screen.findByRole('status')).toBeVisible()
    expect(server.requests).toHaveLength(2)
  })

  it('locks the fields with disabled', () => {
    setup({ props: { disabled: true } })

    expect(screen.getByLabelText(/^New email address/)).toBeDisabled()
    expect(screen.getByRole('button', SUBMIT)).toBeDisabled()
  })

  it.each([
    ['de', 'Bestätigungslink senden'],
    ['de-formal', 'Bestätigungslink senden'],
  ] as const)('speaks %s', async (language, submit) => {
    const user = userEvent.setup()
    setup({ language })

    expect(screen.getByRole('form', { name: 'E-Mail-Adresse ändern' })).toBeVisible()
    await user.type(screen.getByLabelText(/^Neue E-Mail-Adresse/), 'bob@example.com')
    await user.type(screen.getByLabelText(/^Aktuelles Passwort/), FAKE_PASSWORD)
    await user.click(screen.getByRole('button', { name: submit }))

    expect(await screen.findByRole('status')).toHaveTextContent('ist ein Link unterwegs')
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
