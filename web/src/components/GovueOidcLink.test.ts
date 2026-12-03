// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import userEvent from '@testing-library/user-event'
import { render, screen, waitFor } from '@testing-library/vue'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { createClient } from '../api/client'
import { accountRefusal, FakeAccountServer } from '../../example/accountPageServerFake'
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
import GovueOidcLink from './GovueOidcLink.vue'

resetThemeBetweenTests()

afterEach(() => {
  window.history.replaceState(null, '', '/')
})

function setup(
  options: {
    props?: Record<string, unknown>
    server?: FakeAccountServer
    language?: Language
  } = {},
) {
  const server = options.server ?? new FakeAccountServer()
  const navigate = vi.fn<(url: string) => void>()
  const client = clientFor(server)
  const view = render(GovueOidcLink, {
    props: { client, navigate, ...options.props },
    ...inLanguage(options.language ?? 'en'),
  })
  return { server, navigate, ...view }
}

const LINK = { name: 'Link provider' }

describe('GovueOidcLink', () => {
  it('shows the section with its state and one button', () => {
    setup()

    expect(screen.getByRole('heading', { level: 2, name: 'Sign-in provider' })).toBeVisible()
    expect(screen.getByText('This account is not linked to the provider yet.')).toBeVisible()
    expect(screen.getByRole('button', LINK)).toBeEnabled()
  })

  describe('with several providers', () => {
    const PROVIDERS = [
      { name: 'keycloak', label: 'Sign in with Keycloak' },
      { name: 'example-cloud', label: 'Sign in with Example Cloud' },
    ]

    it('shows one button per provider and no single button', () => {
      setup({ props: { providers: PROVIDERS } })

      expect(screen.getByRole('button', { name: 'Sign in with Keycloak' })).toBeEnabled()
      expect(screen.getByRole('button', { name: 'Sign in with Example Cloud' })).toBeEnabled()
      expect(screen.queryByRole('button', LINK)).not.toBeInTheDocument()
    })

    it('posts the name of the pressed provider', async () => {
      const user = userEvent.setup()
      const { server, navigate } = setup({ props: { providers: PROVIDERS } })

      await user.click(screen.getByRole('button', { name: 'Sign in with Example Cloud' }))

      await waitFor(() => expect(navigate).toHaveBeenCalledTimes(1))
      expect(server.requests).toHaveLength(1)
      expect(server.requests[0].body).toEqual({ provider: 'example-cloud' })
    })

    it('locks every button while one link runs', async () => {
      const user = userEvent.setup()
      const { server } = setup({ props: { providers: PROVIDERS } })

      await user.click(screen.getByRole('button', { name: 'Sign in with Keycloak' }))

      const other = screen.getByRole('button', { name: 'Sign in with Example Cloud' })
      expect(other).toBeDisabled()
      expect(other).not.toHaveAttribute('aria-busy', 'true')
      expect(server.requests).toHaveLength(1)
    })

    it('keeps the buttons for a linked account, since the server takes a second link', async () => {
      const user = userEvent.setup()
      const { server } = setup({ props: { providers: PROVIDERS, linked: true } })

      expect(screen.getByText('This account is linked to the provider.')).toBeVisible()
      expect(screen.getAllByRole('button')).toHaveLength(2)

      await user.click(screen.getByRole('button', { name: 'Sign in with Example Cloud' }))

      await waitFor(() => expect(server.requests).toHaveLength(1))
      expect(server.requests[0].body).toEqual({ provider: 'example-cloud' })
    })

    it('falls back to the single button for an empty list', async () => {
      const user = userEvent.setup()
      const { server } = setup({ props: { providers: [] } })

      await user.click(screen.getByRole('button', LINK))

      await waitFor(() => expect(server.requests).toHaveLength(1))
      expect(server.requests[0].body).toEqual({})
    })
  })

  it('posts an empty body without a provider list', async () => {
    const user = userEvent.setup()
    const { server } = setup()

    await user.click(screen.getByRole('button', LINK))

    await waitFor(() => expect(server.requests).toHaveLength(1))
    expect(server.requests[0].body).toEqual({})
  })

  it('has no button for a linked account, since no route unlinks', () => {
    setup({ props: { linked: true } })

    expect(screen.getByText('This account is linked to the provider.')).toBeVisible()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('is hidden by enabled false', () => {
    setup({ props: { enabled: false } })

    expect(screen.queryByRole('heading')).not.toBeInTheDocument()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('gives a bearer client no control and sends no request', () => {
    const server = new FakeAccountServer()
    const client = createClient({ fetch: server.fetch, auth: { mode: 'bearer' } })
    render(GovueOidcLink, { props: { client } })

    expect(screen.queryByRole('heading')).not.toBeInTheDocument()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
    expect(server.requests).toHaveLength(0)
  })

  it('posts to the route, then hands the provider address to navigate and stays busy', async () => {
    const user = userEvent.setup()
    const { server, navigate } = setup()

    await user.click(screen.getByRole('button', LINK))

    await waitFor(() => expect(navigate).toHaveBeenCalledTimes(1))
    expect(navigate).toHaveBeenCalledWith('https://idp.example.test/authorize?state=abc')
    expect(server.requests).toHaveLength(1)
    expect(server.requests[0]).toMatchObject({
      method: 'POST',
      url: '/api/v1/account/oidc/link',
    })
    // The page is on its way out, so a second click starts no second link.
    const busy = screen.getByRole('button', { name: /Link provider$/ })
    expect(busy).toHaveAttribute('aria-busy', 'true')
    expect(busy).toBeDisabled()
    await user.click(busy)
    expect(server.requests).toHaveLength(1)
  })

  it('uses the path override', async () => {
    const user = userEvent.setup()
    const { server, navigate } = setup({
      props: { path: '/profile/idp' },
      server: new FakeAccountServer({ paths: { 'oidc/link': '/profile/idp' } }),
    })

    await user.click(screen.getByRole('button', LINK))

    await waitFor(() => expect(navigate).toHaveBeenCalled())
    expect(server.requests[0].url).toBe('/api/v1/profile/idp')
  })

  it.each([
    'javascript:alert(1)',
    'data:text/html,x',
    '/relative',
    'http://idp.example.test/authorize',
    '',
  ])('refuses the redirect %j and shows the generic text', async (redirect) => {
    const user = userEvent.setup()
    const { navigate } = setup({ server: new FakeAccountServer({ redirect }) })

    await user.click(screen.getByRole('button', LINK))

    expect(await screen.findByRole('alert')).toHaveTextContent('Something went wrong.')
    expect(navigate).not.toHaveBeenCalled()
    expect(screen.getByRole('button', LINK)).not.toHaveAttribute('aria-busy', 'true')
  })

  it('shows a catalogue text when the request fails, and the same button retries', async () => {
    const user = userEvent.setup()
    const { server, navigate } = setup()
    server.refuseNext(() => accountRefusal(503, 'unavailable'))

    await user.click(screen.getByRole('button', LINK))
    expect(await screen.findByRole('alert')).toHaveTextContent('The server is busy.')
    expect(screen.queryByText(/English server text/)).not.toBeInTheDocument()
    expect(navigate).not.toHaveBeenCalled()

    await user.click(screen.getByRole('button', LINK))
    await waitFor(() => expect(navigate).toHaveBeenCalledTimes(1))
    expect(server.requests).toHaveLength(2)
  })

  it('names the wait of a 429', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() =>
      accountRefusal(429, 'too_many_requests', 'x', undefined, { 'Retry-After': '120' }),
    )

    await user.click(screen.getByRole('button', LINK))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Too many attempts. Please try again in about 2 minutes.',
    )
  })

  it('shows a lost session as its own text', async () => {
    const user = userEvent.setup()
    const server = new FakeAccountServer()
    server.signedIn = false
    setup({ server })

    await user.click(screen.getByRole('button', LINK))

    expect(await screen.findByRole('alert')).toHaveTextContent('Your session has ended.')
  })

  it('reads ?link=done and shows the catalogue text as a status', async () => {
    window.history.replaceState(null, '', '/account?link=done')
    setup()

    expect(await screen.findByRole('status')).toHaveTextContent('The provider is linked.')
  })

  it('reads ?link=failed and shows the catalogue text as an alert', async () => {
    window.history.replaceState(null, '', '/account?link=failed')
    setup()

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Linking the provider failed. Nothing was changed.',
    )
  })

  it('shows nothing for any other ?link= value, and never echoes it', () => {
    window.history.replaceState(null, '', '/account?link=%3Cb%3Ehi%3C/b%3E')
    setup()

    expect(screen.queryByRole('status')).not.toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(document.body.textContent).not.toContain('<b>')
  })

  it('locks the button with disabled', () => {
    setup({ props: { disabled: true } })

    expect(screen.getByRole('button', LINK)).toBeDisabled()
  })

  it.each([
    ['de', 'Dieses Konto ist noch nicht mit dem Anbieter verknüpft.'],
    ['de-formal', 'Dieses Konto ist noch nicht mit dem Anbieter verknüpft.'],
  ] as const)('speaks %s', (language, text) => {
    setup({ language })

    expect(screen.getByRole('heading', { name: 'Anmeldeanbieter' })).toBeVisible()
    expect(screen.getByText(text)).toBeVisible()
    expect(screen.getByRole('button', { name: 'Anbieter verknüpfen' })).toBeVisible()
  })

  it('shows the German outcome text', async () => {
    window.history.replaceState(null, '', '/account?link=failed')
    setup({ language: 'de' })

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Das Verknüpfen des Anbieters ist fehlgeschlagen.',
    )
  })

  it.each(LANGUAGES)('has no text of its own in %s', (language) => {
    setup({ language })

    expect(document.body.textContent).not.toMatch(/govue\./)
  })

  it.each(MODES)('names no colour of its own in %s mode', async (mode) => {
    window.history.replaceState(null, '', '/account?link=failed')
    pinMode(mode)
    const { container } = setup()

    await waitFor(() => expect(document.documentElement.dataset.mode).toBe(mode))
    expect(await screen.findByRole('alert')).toBeVisible()
    expect(ownColourClasses(container)).toEqual([])
  })
})
