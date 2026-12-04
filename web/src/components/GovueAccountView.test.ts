// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import userEvent from '@testing-library/user-event'
import { render, screen, waitFor, within } from '@testing-library/vue'
import { describe, expect, it, vi } from 'vitest'
import { h, nextTick } from 'vue'

import { createClient } from '../api/client'
import {
  accountRefusal,
  FAKE_PASSWORD,
  FakeAccountServer,
  type FakeAccountOptions,
} from '../../example/accountPageServerFake'
import {
  clientFor,
  inLanguage,
  LANGUAGES,
  MODES,
  ownColourClasses,
  pinMode,
  resetThemeBetweenTests,
  unlinkInfo,
  type Language,
} from '../../example/accountPageTestKit'
import GovueAccountView from './GovueAccountView.vue'

resetThemeBetweenTests()

function setup(
  options: {
    props?: Record<string, unknown>
    server?: FakeAccountServer
    serverOptions?: FakeAccountOptions
    language?: Language
    slots?: Record<string, unknown>
  } = {},
) {
  const server = options.server ?? new FakeAccountServer(options.serverOptions)
  const onUnauthenticated = vi.fn()
  const client = clientFor(server, { onUnauthenticated })
  const view = render(GovueAccountView, {
    props: { client, ...options.props },
    slots: options.slots as never,
    ...inLanguage(options.language ?? 'en'),
  })
  return { server, onUnauthenticated, ...view }
}

const loaded = () => screen.findByRole('heading', { name: 'Change password' })

type User = ReturnType<typeof userEvent.setup>

// Three sections ask for the current password, so each helper stays in its form.
async function changePassword(user: User) {
  const form = within(screen.getByRole('form', { name: 'Change password' }))
  await user.type(form.getByLabelText(/^Current password/), FAKE_PASSWORD)
  await user.type(form.getByLabelText(/^New password/), 'a much longer new password')
  await user.click(form.getByRole('button', { name: 'Change password' }))
}

/** The provider section, which has a password field of its own. */
function providerSection() {
  const section = screen.getByRole('heading', { name: 'Sign-in provider' }).closest('section')
  return within(section as HTMLElement)
}

async function askDeletion(user: User) {
  const form = within(screen.getByRole('form', { name: 'Delete account' }))
  await user.type(form.getByLabelText(/^Current password/), FAKE_PASSWORD)
  await user.click(form.getByRole('button', { name: 'Delete account' }))
  await nextTick()
  return screen.findByRole('dialog')
}

describe('GovueAccountView', () => {
  it('shows a skeleton and a loading status until the answer arrives', async () => {
    const { container } = setup()

    expect(screen.getByRole('status')).toHaveTextContent('Loading the account')
    expect(container.firstElementChild).toHaveAttribute('aria-busy', 'true')
    expect(screen.queryByRole('form')).not.toBeInTheDocument()

    await loaded()
    expect(screen.queryByText('Loading the account')).not.toBeInTheDocument()
    expect(container.firstElementChild).not.toHaveAttribute('aria-busy')
  })

  it('asks GET info once and shows every section', async () => {
    const { server, emitted } = setup()

    await loaded()
    expect(screen.getByRole('heading', { name: 'Change email address' })).toBeVisible()
    expect(screen.getByRole('heading', { name: 'Sign-in provider' })).toBeVisible()
    expect(screen.getByRole('heading', { name: 'Delete account' })).toBeVisible()
    expect(server.to('info')).toHaveLength(1)
    expect(server.requests[0]).toMatchObject({ method: 'GET', url: '/api/v1/account/info' })
    expect(emitted().loaded).toEqual([[server.info]])
    expect(screen.queryByText(/signs in through a provider/)).not.toBeInTheDocument()
  })

  it('uses the infoPath override', async () => {
    const { server } = setup({
      props: { infoPath: '/profile/info' },
      serverOptions: { paths: { info: '/profile/info' } },
    })

    await loaded()
    expect(server.requests[0].url).toBe('/api/v1/profile/info')
  })

  it('hands the path props to the sections', async () => {
    const user = userEvent.setup()
    const { server } = setup({
      props: { passwordPath: '/profile/password' },
      serverOptions: { paths: { password: '/profile/password' } },
    })

    await loaded()
    await changePassword(user)

    await screen.findByRole('status')
    expect(server.requests.at(-1)?.url).toBe('/api/v1/profile/password')
  })

  it('shows the error state with a catalogue text, never the server text', async () => {
    const server = new FakeAccountServer()
    server.refuseNext(() => accountRefusal(503, 'unavailable', 'English server text'))
    setup({ server })

    expect(
      await screen.findByText('The server is busy. Please try again in a moment.'),
    ).toBeVisible()
    expect(screen.queryByText(/English server text/)).not.toBeInTheDocument()
    expect(screen.queryByRole('form')).not.toBeInTheDocument()
  })

  it('reloads with the retry button of the error state', async () => {
    const user = userEvent.setup()
    const server = new FakeAccountServer()
    server.refuseNext(() => accountRefusal(500, 'internal'))
    const { emitted } = setup({ server })

    await user.click(await screen.findByRole('button', { name: 'Try again' }))

    await loaded()
    expect(server.to('info')).toHaveLength(2)
    expect(emitted().loaded).toHaveLength(1)
  })

  it('tells the client about a dead session and shows its text', async () => {
    const server = new FakeAccountServer()
    server.signedIn = false
    const { onUnauthenticated } = setup({ server })

    expect(await screen.findByText(/Your session has ended/)).toBeVisible()
    expect(onUnauthenticated).toHaveBeenCalledTimes(1)
  })

  it.each([
    ['password', 'Change password'],
    ['email', 'Change email address'],
    ['delete', 'Delete account'],
  ] as const)('hides the %s section when its flag is false', async (flag, heading) => {
    setup({ serverOptions: { info: { [flag]: false } } })

    await screen.findByRole('heading', { name: 'Sign-in provider' })
    expect(screen.queryByRole('heading', { name: heading })).not.toBeInTheDocument()
  })

  it('hides the provider section when oidc is off', async () => {
    setup({ serverOptions: { info: { oidc: { enabled: false, linked: false } } } })

    await loaded()
    expect(screen.queryByRole('heading', { name: 'Sign-in provider' })).not.toBeInTheDocument()
  })

  it('shows one button per provider the info answer names', async () => {
    setup({
      serverOptions: {
        info: {
          oidc: {
            enabled: true,
            linked: false,
            providers: [
              { name: 'keycloak', label: 'Sign in with Keycloak' },
              { name: 'example-cloud', label: 'Sign in with Example Cloud' },
            ],
          },
        },
      },
    })

    expect(await screen.findByRole('button', { name: 'Sign in with Keycloak' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Sign in with Example Cloud' })).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Link provider' })).not.toBeInTheDocument()
  })

  it('shows a linked provider without a button', async () => {
    setup({ serverOptions: { info: { oidc: { enabled: true, linked: true } } } })

    expect(await screen.findByText('This account is linked to the provider.')).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Link provider' })).not.toBeInTheDocument()
  })

  it('lists the identities, unlinks one and asks for the info again', async () => {
    const user = userEvent.setup()
    const { server } = setup({ serverOptions: { info: unlinkInfo() } })

    expect(await screen.findByText('Keycloak')).toBeVisible()
    expect(screen.getByText('Example Cloud')).toBeVisible()

    await user.type(providerSection().getByLabelText(/^Current password/), FAKE_PASSWORD)
    await user.click(screen.getByRole('button', { name: 'Unlink Keycloak' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: 'Unlink' }))

    expect(await screen.findByRole('status')).toHaveTextContent('The provider is unlinked.')
    await waitFor(() => expect(server.to('/info')).toHaveLength(2))
    expect(server.to('/oidc/unlink')).toHaveLength(1)
    expect(server.posts.at(-1)?.body).toEqual({
      id: 'h-keycloak',
      current_password: FAKE_PASSWORD,
    })
    expect(screen.queryByText('Keycloak')).not.toBeInTheDocument()
    expect(screen.getByText('Example Cloud')).toBeVisible()
    // The refresh shows no skeleton and keeps the status.
    expect(screen.getByRole('status')).toHaveTextContent('The provider is unlinked.')
  })

  it('uses the unlink path override', async () => {
    const user = userEvent.setup()
    const { server } = setup({
      props: { oidcUnlinkPath: '/profile/oidc/unlink' },
      serverOptions: { info: unlinkInfo(), paths: { 'oidc/unlink': '/profile/oidc/unlink' } },
    })

    await screen.findByText('Keycloak')
    await user.type(providerSection().getByLabelText(/^Current password/), FAKE_PASSWORD)
    await user.click(screen.getByRole('button', { name: 'Unlink Keycloak' }))
    await user.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Unlink' }),
    )

    await waitFor(() => expect(server.to('/profile/oidc/unlink')).toHaveLength(1))
  })

  it('shows the identities without a button for an account without a password', async () => {
    setup({
      serverOptions: { info: { ...unlinkInfo(), has_password: false } },
    })

    expect(await screen.findByText('Keycloak')).toBeVisible()
    expect(screen.queryByRole('button', { name: /^Unlink/ })).not.toBeInTheDocument()
    expect(
      screen.getByText('A provider can only be unlinked with a password. This account has none.'),
    ).toBeVisible()
  })

  it('shows the identities without a button when the info has no unlink flag', async () => {
    setup({
      serverOptions: {
        info: { oidc: { enabled: true, linked: true, identities: unlinkInfo().oidc.identities } },
      },
    })

    expect(await screen.findByText('Keycloak')).toBeVisible()
    expect(screen.queryByRole('button', { name: /^Unlink/ })).not.toBeInTheDocument()
  })

  it('shows one short text and the provider section for an account without a password', async () => {
    setup({ serverOptions: { info: { has_password: false } } })

    expect(
      await screen.findByText(/This account signs in through a provider and has no password/),
    ).toBeVisible()
    expect(screen.queryByRole('heading', { name: 'Change password' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Change email address' })).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Delete account' })).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Sign-in provider' })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Link provider' })).toBeVisible()
  })

  it('does not claim a provider for an account without a password when oidc is off', async () => {
    setup({
      serverOptions: { info: { has_password: false, oidc: { enabled: false, linked: false } } },
    })

    expect(
      await screen.findByText(
        'This account has no password. Password, email address and deletion are not available here.',
      ),
    ).toBeVisible()
    expect(screen.queryByText(/provider/)).not.toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Sign-in provider' })).not.toBeInTheDocument()
  })

  it('does not claim a provider when the info answer has no oidc entry', async () => {
    setup({ serverOptions: { info: { has_password: false, oidc: undefined } } })

    expect(await screen.findByText(/^This account has no password\./)).toBeVisible()
    expect(screen.queryByText(/signs in through a provider/)).not.toBeInTheDocument()
  })

  it('leaves the no password text out when every password control is off anyway', async () => {
    setup({
      serverOptions: {
        info: { has_password: false, password: false, email: false, delete: false },
      },
    })

    await screen.findByRole('heading', { name: 'Sign-in provider' })
    expect(screen.queryByText(/has no password/)).not.toBeInTheDocument()
  })

  it('gives a bearer client no provider control', async () => {
    const server = new FakeAccountServer()
    const client = createClient({ fetch: server.fetch, auth: { mode: 'bearer' } })
    render(GovueAccountView, { props: { client } })

    await loaded()
    expect(screen.queryByRole('heading', { name: 'Sign-in provider' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Link provider' })).not.toBeInTheDocument()
  })

  it('renders the security slot with the info', async () => {
    setup({
      slots: {
        security: ({ info }: { info: { login: string } }) =>
          h('p', { 'data-testid': 'slot' }, `Passkeys for ${info.login}`),
      },
    })

    expect(await screen.findByTestId('slot')).toHaveTextContent('Passkeys for alice@example.com')
  })

  it('emits passwordChanged after a change', async () => {
    const user = userEvent.setup()
    const { emitted } = setup()

    await loaded()
    await changePassword(user)

    await screen.findByRole('status')
    expect(emitted().passwordChanged).toHaveLength(1)
  })

  it('emits deletionQueued after a confirmed deletion', async () => {
    const user = userEvent.setup()
    const { emitted, server } = setup()

    await loaded()
    const dialog = await askDeletion(user)
    await user.click(within(dialog).getByRole('button', { name: 'Delete account' }))

    await waitFor(() => expect(emitted().deletionQueued).toHaveLength(1))
    expect(server.to('delete')).toHaveLength(1)
  })

  it('passes graceDays to the deletion question', async () => {
    const user = userEvent.setup()
    setup({ props: { graceDays: 14 } })

    await loaded()

    expect(await askDeletion(user)).toHaveAccessibleDescription(/After 14 days/)
  })

  it.each([
    ['de', 'Passwort ändern', 'Anbieter verknüpfen'],
    ['de-formal', 'Passwort ändern', 'Anbieter verknüpfen'],
  ] as const)('speaks %s', async (language, heading, link) => {
    setup({ language })

    expect(await screen.findByRole('heading', { name: heading })).toBeVisible()
    expect(screen.getByRole('button', { name: link })).toBeVisible()
    expect(screen.getByRole('heading', { name: 'Konto löschen' })).toBeVisible()
  })

  it('shows the German loading and no password texts', async () => {
    const { container } = setup({
      language: 'de',
      serverOptions: { info: { has_password: false } },
    })

    expect(screen.getByRole('status')).toHaveTextContent('Das Konto wird geladen')
    expect(container).toBeTruthy()
    expect(await screen.findByText(/hat kein Passwort/)).toBeVisible()
  })

  it('shows the German neutral no password text when oidc is off', async () => {
    setup({
      language: 'de',
      serverOptions: { info: { has_password: false, oidc: { enabled: false, linked: false } } },
    })

    expect(await screen.findByText(/^Dieses Konto hat kein Passwort\./)).toBeVisible()
    expect(screen.queryByText(/Anbieter/)).not.toBeInTheDocument()
  })

  it.each(LANGUAGES)('has no text of its own in %s', async (language) => {
    setup({ language })

    await screen.findAllByRole('heading')
    await waitFor(() => expect(screen.queryByRole('status')).not.toBeInTheDocument())
    expect(document.body.textContent).not.toMatch(/govue\./)
  })

  it.each(MODES)('names no colour of its own in %s mode', async (mode) => {
    pinMode(mode)
    const { container } = setup()

    await waitFor(() => expect(document.documentElement.dataset.mode).toBe(mode))
    await loaded()
    expect(ownColourClasses(container)).toEqual([])
  })
})
