// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import userEvent from '@testing-library/user-event'
import { render, screen, waitFor, within } from '@testing-library/vue'
import { describe, expect, it } from 'vitest'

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
  TWO_IDENTITIES,
  unlinkInfo,
  type Language,
} from '../../example/accountPageTestKit'
import GovueOidcLink from './GovueOidcLink.vue'

resetThemeBetweenTests()

type User = ReturnType<typeof userEvent.setup>

function setup(
  options: {
    props?: Record<string, unknown>
    identities?: Array<{ id: string; provider?: string; label?: string }>
    language?: Language
    server?: FakeAccountServer
  } = {},
) {
  const identities = options.identities ?? TWO_IDENTITIES
  const server = options.server ?? new FakeAccountServer({ info: unlinkInfo(identities) })
  const client = clientFor(server)
  const view = render(GovueOidcLink, {
    props: {
      client,
      linked: identities.length > 0,
      identities,
      unlink: true,
      hasPassword: true,
      ...options.props,
    },
    ...inLanguage(options.language ?? 'en'),
  })
  return { server, ...view }
}

const PASSWORD = /^Current password/

async function typePassword(user: User, value = FAKE_PASSWORD) {
  await user.type(screen.getByLabelText(PASSWORD), value)
}

/** Types the password and presses the button of one provider. */
async function ask(user: User, name = 'Unlink Keycloak') {
  await typePassword(user)
  await user.click(screen.getByRole('button', { name }))
  return screen.findByRole('dialog')
}

describe('GovueOidcLink unlink', () => {
  it('lists every identity by its provider and shows nothing else of it', () => {
    setup()

    const list = screen.getByRole('list', { name: 'Linked sign-in providers' })
    expect(within(list).getAllByRole('listitem')).toHaveLength(2)
    expect(within(list).getByText('Keycloak')).toBeVisible()
    expect(within(list).getByText('Example Cloud')).toBeVisible()
    expect(document.body.textContent).not.toContain('h-keycloak')
    expect(document.body.innerHTML).not.toContain('h-cloud')
  })

  it('has a button of at least 44px per identity, named by the provider', () => {
    setup()

    for (const name of ['Unlink Keycloak', 'Unlink Example Cloud']) {
      expect(screen.getByRole('button', { name })).toHaveClass('min-h-11')
    }
  })

  it('names an identity of an unknown provider, and numbers two of one provider', () => {
    setup({
      identities: [
        { id: 'a', provider: 'keycloak', label: 'Keycloak' },
        { id: 'b', provider: 'keycloak', label: 'Keycloak' },
        { id: 'c' },
      ],
    })

    expect(screen.getByText('Keycloak (1)')).toBeVisible()
    expect(screen.getByText('Keycloak (2)')).toBeVisible()
    expect(screen.getByText('Linked identity')).toBeVisible()
  })

  it('asks for the password before the question and sends nothing', async () => {
    const user = userEvent.setup()
    const { server } = setup()

    await user.click(screen.getByRole('button', { name: 'Unlink Keycloak' }))

    expect(await screen.findByText('Please fill in this field.')).toBeVisible()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(server.requests).toHaveLength(0)
  })

  it('names the provider in the question and sends nothing before the confirm', async () => {
    const user = userEvent.setup()
    const { server } = setup()

    const dialog = await ask(user)

    expect(dialog).toHaveAccessibleName('Unlink this provider?')
    expect(within(dialog).getByText('Keycloak')).toBeVisible()
    expect(server.requests).toHaveLength(0)
  })

  it('sends nothing when the question is cancelled', async () => {
    const user = userEvent.setup()
    const { server } = setup()

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))

    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(server.requests).toHaveLength(0)
    expect(screen.getByText('Keycloak')).toBeVisible()
  })

  it('posts the handle and the password after the confirm, drops the entry and emits', async () => {
    const user = userEvent.setup()
    const { server, emitted } = setup()

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }))

    expect(await screen.findByRole('status')).toHaveTextContent('The provider is unlinked.')
    expect(server.posts).toHaveLength(1)
    expect(server.posts[0].url).toMatch(/\/account\/oidc\/unlink$/)
    expect(server.posts[0].body).toEqual({ id: 'h-keycloak', current_password: FAKE_PASSWORD })
    expect(screen.queryByText('Keycloak')).not.toBeInTheDocument()
    expect(screen.getByText('Example Cloud')).toBeVisible()
    expect(emitted().unlinked).toHaveLength(1)
    expect(screen.getByLabelText(PASSWORD)).toHaveValue('')
  })

  it('says the account is not linked after the last identity went', async () => {
    const user = userEvent.setup()
    setup({ identities: [{ id: 'only', provider: 'keycloak', label: 'Keycloak' }] })

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }))

    expect(await screen.findByText('This account is not linked to the provider yet.')).toBeVisible()
    expect(screen.queryByRole('list')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Link provider' })).toBeVisible()
  })

  it('shows a wrong password on the field and keeps the list', async () => {
    const user = userEvent.setup()
    const { server } = setup()

    await typePassword(user, 'not the password')
    await user.click(screen.getByRole('button', { name: 'Unlink Keycloak' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }))

    expect(await screen.findByText('The current password is not correct.')).toBeVisible()
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(server.posts).toHaveLength(1)
    expect(screen.getByText('Keycloak')).toBeVisible()
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('says why the last sign in method stays, in a catalogue text', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() => accountRefusal(409, 'last_sign_in_method', 'An English server text.'))

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'This is the only way to sign in to this account, so it cannot be unlinked.',
    )
    expect(screen.queryByText(/English server text/)).not.toBeInTheDocument()
    expect(screen.getByText('Keycloak')).toBeVisible()
  })

  it('drops an identity the server no longer knows and says so', async () => {
    const user = userEvent.setup()
    const { server, emitted } = setup()
    server.refuseNext(() => accountRefusal(404, 'not_found'))

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'This provider is not linked any more. The list was updated.',
    )
    expect(screen.queryByText('Keycloak')).not.toBeInTheDocument()
    expect(emitted().unlinked).toHaveLength(1)
  })

  it('names the wait of a 429 and keeps the list', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() =>
      accountRefusal(429, 'too_many_requests', 'x', undefined, { 'Retry-After': '120' }),
    )

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Too many attempts. Please try again in about 2 minutes.',
    )
    expect(screen.getByText('Keycloak')).toBeVisible()
  })

  it('shows a lost session as its own text', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.signedIn = false

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('Your session has ended.')
  })

  it('shows a refused request as such, not as a wrong password', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() => accountRefusal(403, 'permission_denied'))

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('The request was refused.')
  })

  it('shows a generic text for a server failure', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() => accountRefusal(500, 'internal', 'a cause'))

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('Something went wrong.')
    expect(screen.queryByText(/a cause/)).not.toBeInTheDocument()
  })

  it('has no button and says why for an account without a password', () => {
    const { server } = setup({ props: { hasPassword: false } })

    expect(screen.getByText('Keycloak')).toBeVisible()
    expect(screen.queryByRole('button', { name: /^Unlink/ })).not.toBeInTheDocument()
    expect(screen.queryByLabelText(PASSWORD)).not.toBeInTheDocument()
    expect(
      screen.getByText('A provider can only be unlinked with a password. This account has none.'),
    ).toBeVisible()
    expect(server.requests).toHaveLength(0)
  })

  it('lists the identities without a button when the site has no unlink', () => {
    setup({ props: { unlink: false } })

    expect(screen.getByText('Keycloak')).toBeVisible()
    expect(screen.queryByRole('button', { name: /^Unlink/ })).not.toBeInTheDocument()
    expect(screen.queryByLabelText(PASSWORD)).not.toBeInTheDocument()
  })

  it('posts to the path override', async () => {
    const user = userEvent.setup()
    const { server } = setup({ props: { unlinkPath: '/profile/oidc/unlink' } })

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }))

    await waitFor(() => expect(server.posts).toHaveLength(1))
    expect(server.posts[0].url).toMatch(/\/profile\/oidc\/unlink$/)
  })

  it('follows a new list from its parent', async () => {
    const { rerender } = setup()

    await rerender({ identities: [TWO_IDENTITIES[1]] })

    expect(screen.queryByText('Keycloak')).not.toBeInTheDocument()
    expect(screen.getByText('Example Cloud')).toBeVisible()
  })

  it('locks the buttons with disabled', () => {
    setup({ props: { disabled: true } })

    expect(screen.getByRole('button', { name: 'Unlink Keycloak' })).toBeDisabled()
  })

  it.each([
    ['de', 'Keycloak trennen', 'Diesen Anbieter trennen?'],
    ['de-formal', 'Keycloak trennen', 'Diesen Anbieter trennen?'],
  ] as const)('speaks %s', async (language, button, title) => {
    const user = userEvent.setup()
    setup({ language })

    await user.type(screen.getByLabelText(/^Aktuelles Passwort/), FAKE_PASSWORD)
    await user.click(screen.getByRole('button', { name: button }))

    expect(await screen.findByRole('dialog')).toHaveAccessibleName(title)
  })

  it('speaks the formal German without "du"', async () => {
    const user = userEvent.setup()
    setup({ language: 'de-formal' })

    await user.type(screen.getByLabelText(/^Aktuelles Passwort/), FAKE_PASSWORD)
    await user.click(screen.getByRole('button', { name: 'Keycloak trennen' }))

    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveAccessibleDescription(/Sie können sich danach nicht mehr/)
    expect(dialog).not.toHaveAccessibleDescription(/\bdu\b|\bdich\b/i)
  })

  it.each(LANGUAGES)('has no text of its own in %s', async (language) => {
    const user = userEvent.setup()
    setup({ language })

    expect(document.body.textContent).not.toMatch(/govue\./)

    const field = screen.getByLabelText(/^(Current|Aktuelles) /)
    await user.type(field, FAKE_PASSWORD)
    await user.click(within(screen.getAllByRole('listitem')[0]).getByRole('button'))
    expect((await screen.findByRole('dialog')).textContent).not.toMatch(/govue\./)
  })

  it.each(MODES)('names no colour of its own in %s mode', async (mode) => {
    const user = userEvent.setup()
    pinMode(mode)
    const { container, server } = setup()
    server.refuseNext(() => accountRefusal(409, 'last_sign_in_method'))

    const dialog = await ask(user)
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }))

    await waitFor(() => expect(document.documentElement.dataset.mode).toBe(mode))
    expect(await screen.findByRole('alert')).toBeVisible()
    expect(ownColourClasses(container)).toEqual([])
  })
})
