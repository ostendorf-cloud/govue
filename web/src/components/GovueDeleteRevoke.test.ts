// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import userEvent from '@testing-library/user-event'
import { render, screen, waitFor } from '@testing-library/vue'
import { afterEach, describe, expect, it, vi } from 'vitest'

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
import GovueDeleteRevoke from './GovueDeleteRevoke.vue'

resetThemeBetweenTests()

const TOKEN = 'revoke-token'

afterEach(() => {
  vi.restoreAllMocks()
  window.history.replaceState(null, '', '/')
})

function setup(
  options: {
    props?: Record<string, unknown>
    server?: FakeAccountServer
    language?: Language
    url?: string
  } = {},
) {
  window.history.replaceState(null, '', options.url ?? `/cancel-deletion?token=${TOKEN}&x=1`)
  const server = options.server ?? new FakeAccountServer()
  const onUnauthenticated = vi.fn()
  const client = clientFor(server, { onUnauthenticated })
  const view = render(GovueDeleteRevoke, {
    props: { client, ...options.props },
    ...inLanguage(options.language ?? 'en'),
  })
  return { server, onUnauthenticated, ...view }
}

const REVOKE = { name: 'Cancel deletion' }

describe('GovueDeleteRevoke', () => {
  it('names the page and offers one button', async () => {
    setup()

    expect(screen.getByRole('heading', { level: 2, name: 'Cancel account deletion' })).toBeVisible()
    expect(screen.getByText(/No login is needed/)).toBeVisible()
    await waitFor(() => expect(screen.getByRole('button', REVOKE)).toBeEnabled())
  })

  it('is hidden by enabled false', () => {
    setup({ props: { enabled: false } })

    expect(screen.queryByRole('heading')).not.toBeInTheDocument()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('takes the token out of the address bar with replaceState and keeps the rest', async () => {
    const replace = vi.spyOn(window.history, 'replaceState')
    setup()

    await waitFor(() => expect(screen.getByRole('button', REVOKE)).toBeEnabled())
    expect(replace).toHaveBeenCalled()
    expect(window.location.search).toBe('?x=1')
    expect(window.location.href).not.toContain(TOKEN)
  })

  it('never shows or stores the token, and posts nothing on load', async () => {
    const set = vi.spyOn(Storage.prototype, 'setItem')
    const { server } = setup()

    await waitFor(() => expect(screen.getByRole('button', REVOKE)).toBeEnabled())
    expect(document.documentElement.outerHTML).not.toContain(TOKEN)
    expect(set).not.toHaveBeenCalled()
    expect(localStorage.length).toBe(0)
    expect(sessionStorage.length).toBe(0)
    expect(document.cookie).not.toContain(TOKEN)
    expect(server.requests).toHaveLength(0)
  })

  it('posts the token after the click only, needs no session and emits revoked', async () => {
    const user = userEvent.setup()
    const server = new FakeAccountServer()
    server.signedIn = false
    const { emitted, onUnauthenticated } = setup({ server })

    await waitFor(() => expect(screen.getByRole('button', REVOKE)).toBeEnabled())
    await user.click(screen.getByRole('button', REVOKE))

    expect(await screen.findByRole('status')).toHaveTextContent(
      'The deletion is cancelled. All sessions have ended, so a new login is needed.',
    )
    expect(server.requests).toHaveLength(1)
    expect(server.requests[0]).toMatchObject({
      method: 'POST',
      url: '/api/v1/account/delete/revoke',
      body: { token: TOKEN },
    })
    expect(emitted().revoked).toEqual([[{ sessions_ended: true }]])
    expect(onUnauthenticated).not.toHaveBeenCalled()
    expect(screen.queryByText(/Ending the sessions failed/)).not.toBeInTheDocument()
    expect(document.documentElement.outerHTML).not.toContain(TOKEN)
  })

  it('says what is left when a session could not be ended', async () => {
    const user = userEvent.setup()
    setup({ server: new FakeAccountServer({ sessionsEnded: false }) })

    await waitFor(() => expect(screen.getByRole('button', REVOKE)).toBeEnabled())
    await user.click(screen.getByRole('button', REVOKE))

    expect(await screen.findByRole('status')).toHaveTextContent('The deletion is cancelled.')
    expect(screen.getByText(/Ending the sessions failed/)).toBeVisible()
  })

  it('uses the path and the parameter overrides', async () => {
    const user = userEvent.setup()
    const { server } = setup({
      url: '/cancel-deletion?t=abc',
      props: { path: '/profile/undo', tokenParam: 't' },
      server: new FakeAccountServer({
        revokeToken: 'abc',
        paths: { 'delete/revoke': '/profile/undo' },
      }),
    })

    await waitFor(() => expect(screen.getByRole('button', REVOKE)).toBeEnabled())
    await user.click(screen.getByRole('button', REVOKE))

    await screen.findByRole('status')
    expect(server.requests[0].url).toBe('/api/v1/profile/undo')
    expect(server.requests[0].body).toEqual({ token: 'abc' })
  })

  // ClearDeletion is atomic, so a failed request left the token alone.
  it.each([
    [500, 'internal', 'Something went wrong.'],
    [503, 'unavailable', 'The server is busy.'],
  ])('keeps the token after a %i and retries with the same button', async (status, code, text) => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() => accountRefusal(status, code))

    await waitFor(() => expect(screen.getByRole('button', REVOKE)).toBeEnabled())
    await user.click(screen.getByRole('button', REVOKE))
    expect(await screen.findByRole('alert')).toHaveTextContent(text)
    expect(screen.getByRole('button', REVOKE)).toBeEnabled()

    await user.click(screen.getByRole('button', REVOKE))

    expect(await screen.findByRole('status')).toBeVisible()
    expect(server.requests.map((r) => r.body)).toEqual([{ token: TOKEN }, { token: TOKEN }])
  })

  it('does not treat a 401 as a lost session', async () => {
    const user = userEvent.setup()
    const { server, onUnauthenticated } = setup()
    server.refuseNext(() => accountRefusal(401, 'unauthenticated'))

    await waitFor(() => expect(screen.getByRole('button', REVOKE)).toBeEnabled())
    await user.click(screen.getByRole('button', REVOKE))

    expect(await screen.findByRole('alert')).toBeVisible()
    expect(onUnauthenticated).not.toHaveBeenCalled()
  })

  it('shows token_invalid as its text and stops offering the used token', async () => {
    const user = userEvent.setup()
    const { server } = setup({ server: new FakeAccountServer({ revokeToken: 'another' }) })

    await waitFor(() => expect(screen.getByRole('button', REVOKE)).toBeEnabled())
    await user.click(screen.getByRole('button', REVOKE))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'This link is not valid any more. It has expired or was used already.',
    )
    expect(screen.queryByText(/English server text/)).not.toBeInTheDocument()
    expect(screen.getByRole('button', REVOKE)).toBeDisabled()
    expect(server.requests).toHaveLength(1)
  })

  it('names the wait of a 429', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() =>
      accountRefusal(429, 'too_many_requests', 'x', undefined, { 'Retry-After': '3600' }),
    )

    await waitFor(() => expect(screen.getByRole('button', REVOKE)).toBeEnabled())
    await user.click(screen.getByRole('button', REVOKE))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Too many attempts. Please try again',
    )
  })

  it('says the link is incomplete when the address holds no token', async () => {
    const { server } = setup({ url: '/cancel-deletion' })

    expect(await screen.findByRole('alert')).toHaveTextContent('This link is incomplete.')
    expect(screen.getByRole('button', REVOKE)).toBeDisabled()
    expect(server.requests).toHaveLength(0)
  })

  it.each(['de', 'de-formal'] as const)('speaks %s', async (language) => {
    const user = userEvent.setup()
    setup({ language })

    expect(screen.getByRole('heading', { name: 'Kontolöschung abbrechen' })).toBeVisible()
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Löschung abbrechen' })).toBeEnabled(),
    )
    await user.click(screen.getByRole('button', { name: 'Löschung abbrechen' }))

    expect(await screen.findByRole('status')).toHaveTextContent('Die Löschung ist abgebrochen.')
  })

  it.each(LANGUAGES)('has no text of its own in %s', (language) => {
    setup({ language })

    expect(document.body.textContent).not.toMatch(/govue\./)
  })

  it.each(MODES)('names no colour of its own in %s mode', async (mode) => {
    pinMode(mode)
    const { container } = setup()

    await waitFor(() => expect(document.documentElement.dataset.mode).toBe(mode))
    expect(screen.getByRole('heading')).toBeVisible()
    expect(ownColourClasses(container)).toEqual([])
  })
})
