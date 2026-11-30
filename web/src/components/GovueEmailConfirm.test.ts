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
import GovueEmailConfirm from './GovueEmailConfirm.vue'

resetThemeBetweenTests()

const TOKEN = 'mail-token'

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
  window.history.replaceState(null, '', options.url ?? `/confirm-email?token=${TOKEN}&x=1`)
  const server = options.server ?? new FakeAccountServer()
  const onUnauthenticated = vi.fn()
  const client = clientFor(server, { onUnauthenticated })
  const view = render(GovueEmailConfirm, {
    props: { client, ...options.props },
    ...inLanguage(options.language ?? 'en'),
  })
  return { server, onUnauthenticated, ...view }
}

const CONFIRM = { name: 'Confirm address' }

describe('GovueEmailConfirm', () => {
  it('names the page and offers one button', async () => {
    setup()

    expect(screen.getByRole('heading', { level: 2, name: 'Confirm email address' })).toBeVisible()
    expect(screen.getByText(/No login is needed/)).toBeVisible()
    await waitFor(() => expect(screen.getByRole('button', CONFIRM)).toBeEnabled())
  })

  it('is hidden by enabled false', () => {
    setup({ props: { enabled: false } })

    expect(screen.queryByRole('heading')).not.toBeInTheDocument()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
  })

  it('takes the token out of the address bar with replaceState and keeps the rest', async () => {
    const replace = vi.spyOn(window.history, 'replaceState')
    setup()

    await waitFor(() => expect(screen.getByRole('button', CONFIRM)).toBeEnabled())
    expect(replace).toHaveBeenCalled()
    expect(window.location.search).toBe('?x=1')
    expect(window.location.href).not.toContain(TOKEN)
  })

  it('never shows or stores the token, and posts nothing on load', async () => {
    const set = vi.spyOn(Storage.prototype, 'setItem')
    const { server } = setup()

    await waitFor(() => expect(screen.getByRole('button', CONFIRM)).toBeEnabled())
    expect(document.documentElement.outerHTML).not.toContain(TOKEN)
    expect(set).not.toHaveBeenCalled()
    expect(localStorage.length).toBe(0)
    expect(sessionStorage.length).toBe(0)
    expect(document.cookie).not.toContain(TOKEN)
    expect(server.requests).toHaveLength(0)
  })

  it('posts the token after the click only, needs no session and emits confirmed', async () => {
    const user = userEvent.setup()
    const server = new FakeAccountServer()
    server.signedIn = false
    const { emitted, onUnauthenticated } = setup({ server })

    await waitFor(() => expect(screen.getByRole('button', CONFIRM)).toBeEnabled())
    await user.click(screen.getByRole('button', CONFIRM))

    expect(await screen.findByRole('status')).toHaveTextContent(
      'The address is confirmed and is the login now. Please log in with it.',
    )
    expect(server.requests).toHaveLength(1)
    expect(server.requests[0]).toMatchObject({
      method: 'POST',
      url: '/api/v1/account/email/confirm',
      body: { token: TOKEN },
    })
    expect(emitted().confirmed).toHaveLength(1)
    expect(onUnauthenticated).not.toHaveBeenCalled()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
    expect(document.documentElement.outerHTML).not.toContain(TOKEN)
  })

  it('uses the path and the parameter overrides', async () => {
    const user = userEvent.setup()
    const { server } = setup({
      url: '/confirm-email?t=abc',
      props: { path: '/profile/mail/ok', tokenParam: 't' },
      server: new FakeAccountServer({
        mailToken: 'abc',
        paths: { 'email/confirm': '/profile/mail/ok' },
      }),
    })

    await waitFor(() => expect(screen.getByRole('button', CONFIRM)).toBeEnabled())
    await user.click(screen.getByRole('button', CONFIRM))

    await screen.findByRole('status')
    expect(server.requests[0].url).toBe('/api/v1/profile/mail/ok')
    expect(server.requests[0].body).toEqual({ token: 'abc' })
    expect(window.location.search).toBe('')
  })

  it('keeps the token after a refusal that left it alone and retries with the same button', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() => accountRefusal(429, 'too_many_requests'))

    await waitFor(() => expect(screen.getByRole('button', CONFIRM)).toBeEnabled())
    await user.click(screen.getByRole('button', CONFIRM))
    expect(await screen.findByRole('alert')).toHaveTextContent('Too many attempts.')
    expect(screen.getByRole('button', CONFIRM)).toBeEnabled()

    await user.click(screen.getByRole('button', CONFIRM))

    expect(await screen.findByRole('status')).toBeVisible()
    expect(server.requests.map((r) => r.body)).toEqual([{ token: TOKEN }, { token: TOKEN }])
  })

  it.each([
    [500, 'internal'],
    [503, 'unavailable'],
  ])(
    'drops the token after a %i and asks for a new link, since the server took it',
    async (status, code) => {
      const user = userEvent.setup()
      const { server } = setup()
      server.refuseNext(() => accountRefusal(status, code))

      await waitFor(() => expect(screen.getByRole('button', CONFIRM)).toBeEnabled())
      await user.click(screen.getByRole('button', CONFIRM))

      expect(await screen.findByRole('alert')).toHaveTextContent(
        'The change may not have gone through, and this link is used up. Please request a new link.',
      )
      expect(screen.getByRole('button', CONFIRM)).toBeDisabled()
      expect(server.requests).toHaveLength(1)
    },
  )

  it('does not treat a 401 as a lost session', async () => {
    const user = userEvent.setup()
    const { server, onUnauthenticated } = setup()
    server.refuseNext(() => accountRefusal(401, 'unauthenticated'))

    await waitFor(() => expect(screen.getByRole('button', CONFIRM)).toBeEnabled())
    await user.click(screen.getByRole('button', CONFIRM))

    expect(await screen.findByRole('alert')).toBeVisible()
    expect(onUnauthenticated).not.toHaveBeenCalled()
  })

  it('shows token_invalid as its text and stops offering the used token', async () => {
    const user = userEvent.setup()
    const { server } = setup({ server: new FakeAccountServer({ mailToken: 'another' }) })

    await waitFor(() => expect(screen.getByRole('button', CONFIRM)).toBeEnabled())
    await user.click(screen.getByRole('button', CONFIRM))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'This link is not valid any more. It has expired or was used already.',
    )
    expect(screen.queryByText(/English server text/)).not.toBeInTheDocument()
    expect(screen.getByRole('button', CONFIRM)).toBeDisabled()
    expect(server.requests).toHaveLength(1)
  })

  it('names the wait of a 429', async () => {
    const user = userEvent.setup()
    const { server } = setup()
    server.refuseNext(() =>
      accountRefusal(429, 'too_many_requests', 'x', undefined, { 'Retry-After': '300' }),
    )

    await waitFor(() => expect(screen.getByRole('button', CONFIRM)).toBeEnabled())
    await user.click(screen.getByRole('button', CONFIRM))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Too many attempts. Please try again in about 5 minutes.',
    )
  })

  it('says the link is incomplete when the address holds no token', async () => {
    const { server } = setup({ url: '/confirm-email' })

    expect(await screen.findByRole('alert')).toHaveTextContent('This link is incomplete.')
    expect(screen.getByRole('button', CONFIRM)).toBeDisabled()
    expect(server.requests).toHaveLength(0)
  })

  it.each([
    ['de', 'Die Adresse ist bestätigt und jetzt der Login. Bitte melde dich damit an.'],
    ['de-formal', 'Die Adresse ist bestätigt und jetzt der Login. Bitte melden Sie sich damit an.'],
  ] as const)('speaks %s', async (language, done) => {
    const user = userEvent.setup()
    setup({ language })

    expect(screen.getByRole('heading', { name: 'E-Mail-Adresse bestätigen' })).toBeVisible()
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Adresse bestätigen' })).toBeEnabled(),
    )
    await user.click(screen.getByRole('button', { name: 'Adresse bestätigen' }))

    expect(await screen.findByRole('status')).toHaveTextContent(done)
  })

  it('shows the German incomplete link text', async () => {
    setup({ language: 'de', url: '/confirm-email' })

    expect(await screen.findByRole('alert')).toHaveTextContent('Dieser Link ist unvollständig.')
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
