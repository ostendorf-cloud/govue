// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import userEvent from '@testing-library/user-event'
import { render, screen, waitFor } from '@testing-library/vue'
import { describe, expect, it, vi } from 'vitest'

import { createClient } from '../api/client'
import { createGovueI18n } from '../i18n/plugin'
import GovueLoginForm from './GovueLoginForm.vue'

/** answer builds a Response the fake fetch hands back. */
function answer(status: number, body?: unknown, headers: Record<string, string> = {}): Response {
  return new Response(body === undefined ? null : JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json', ...headers },
  })
}

function failure(status: number, code: string, message = 'An English server text.') {
  return answer(status, { error: { code, message } })
}

function setup(respond: () => Promise<Response> | Response, props: Record<string, unknown> = {}) {
  const fetchMock = vi.fn<typeof globalThis.fetch>(async () => respond())
  const client = createClient({ fetch: fetchMock })
  const view = render(GovueLoginForm, { props: { client, ...props } })
  return { fetchMock, ...view }
}

async function fill(user: ReturnType<typeof userEvent.setup>) {
  await user.type(screen.getByLabelText(/^Login/), 'alice@example.com')
  await user.type(screen.getByLabelText(/^Password/), 'a fake password for tests')
  await user.type(screen.getByLabelText(/^Code from/), '123456')
}

describe('GovueLoginForm one step markup', () => {
  it('is pinned, with and without the steps prop', () => {
    const client = createClient({ fetch: vi.fn() })
    const plain = render(GovueLoginForm, { props: { client } })
    const html = plain.container.innerHTML
    plain.unmount()
    const explicit = render(GovueLoginForm, { props: { client, steps: 'one' } })

    expect(explicit.container.innerHTML).toBe(html)
    expect(html.replace(/></g, '>\n<')).toMatchInlineSnapshot(`
      "<form class="flex flex-col gap-4" novalidate="" aria-label="Log in">
      <div class="flex flex-col gap-1.5">
      <label for="v-0" class="text-sm font-medium text-text">Login <!-- Spelled out: an asterisk alone is a convention not everybody knows,
                 and a screen reader reads it as "star". -->
      <span class="font-normal text-text-muted">(required)</span>
      </label>
      <input id="v-0" type="text" class="w-full min-h-11 rounded-md border bg-surface px-3 text-base text-text transition-colors placeholder:text-text-faint border-border-strong hover:border-accent" required="" autocomplete="username">
      <!--v-if-->
      <!-- role="alert" announces the error the moment it appears, and it names
               the field, so hearing it out of context still says what to fix. -->
      <!--v-if-->
      </div>
      <div class="flex flex-col gap-1.5">
      <label for="v-1" class="text-sm font-medium text-text">Password <!-- Spelled out: an asterisk alone is a convention not everybody knows,
                 and a screen reader reads it as "star". -->
      <span class="font-normal text-text-muted">(required)</span>
      </label>
      <input id="v-1" type="password" class="w-full min-h-11 rounded-md border bg-surface px-3 text-base text-text transition-colors placeholder:text-text-faint border-border-strong hover:border-accent" required="" autocomplete="current-password">
      <!--v-if-->
      <!-- role="alert" announces the error the moment it appears, and it names
               the field, so hearing it out of context still says what to fix. -->
      <!--v-if-->
      </div>
      <div class="flex flex-col gap-1.5">
      <label for="v-2" class="text-sm font-medium text-text">Code from your authenticator app <!-- Spelled out: an asterisk alone is a convention not everybody knows,
                 and a screen reader reads it as "star". -->
      <span class="font-normal text-text-muted">(required)</span>
      </label>
      <input id="v-2" type="text" class="w-full min-h-11 rounded-md border bg-surface px-3 text-base text-text transition-colors placeholder:text-text-faint border-border-strong hover:border-accent" required="" autocomplete="one-time-code" inputmode="numeric" aria-describedby="v-2-hint">
      <p id="v-2-hint" class="text-sm text-text-muted">Six digits. A code works once.</p>
      <!-- role="alert" announces the error the moment it appears, and it names
               the field, so hearing it out of context still says what to fix. -->
      <!--v-if-->
      </div>
      <!-- A failure that is not about one field. It is announced when it
               appears, and the request id is there for a bug report. -->
      <!--v-if-->
      <button type="submit" class="inline-flex min-h-11 items-center justify-center gap-2 rounded-md px-4 text-base font-medium transition-colors bg-accent-strong text-accent-on hover:bg-accent-strong-hover w-full">
      <!-- The spinner keeps its own box, so the label does not shift when it
               appears. prefers-reduced-motion in base.css stops it turning and
               leaves it as a plain marker. -->
      <!--v-if-->
      <!--v-if-->Log in</button>
      </form>"
    `)
  })
})

describe('GovueLoginForm', () => {
  it('names the form and labels every field', () => {
    setup(() => answer(200, { login: 'x' }))

    expect(screen.getByRole('form', { name: 'Log in' })).toBeVisible()
    expect(screen.getByLabelText(/^Login/)).toBeRequired()
    expect(screen.getByLabelText(/^Login/)).toHaveAttribute('autocomplete', 'username')
    expect(screen.getByLabelText(/^Password/)).toHaveAttribute('type', 'password')
    expect(screen.getByLabelText(/^Password/)).toHaveAttribute('autocomplete', 'current-password')
    expect(screen.getByLabelText(/^Code from/)).toHaveAttribute('autocomplete', 'one-time-code')
    expect(screen.getByLabelText(/^Code from/)).toHaveAccessibleDescription(/Six digits/)
    expect(screen.getByRole('button', { name: 'Log in' })).toHaveAttribute('type', 'submit')
  })

  it('asks for every field before it sends anything', async () => {
    const user = userEvent.setup()
    const { fetchMock } = setup(() => answer(200, { login: 'x' }))

    await user.click(screen.getByRole('button', { name: 'Log in' }))

    expect(screen.getAllByText('Please fill in this field.')).toHaveLength(3)
    expect(screen.getByLabelText(/^Login/)).toHaveAttribute('aria-invalid', 'true')
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('posts the three fields as one JSON object and hands the answer on', async () => {
    const user = userEvent.setup()
    const { fetchMock, emitted } = setup(() =>
      answer(200, { login: 'alice@example.com', token: 't' }),
    )

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Log in' }))

    await waitFor(() => expect(emitted().success).toHaveLength(1))
    expect(emitted().success[0]).toEqual([{ login: 'alice@example.com', token: 't' }])

    const [url, init] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/account/login')
    expect(init?.method).toBe('POST')
    expect(JSON.parse(init?.body as string)).toEqual({
      login: 'alice@example.com',
      password: 'a fake password for tests',
      code: '123456',
    })
    // The form assumes no cookie and no token: it sends no auth header of its own.
    expect(init?.headers).not.toHaveProperty('Authorization')
  })

  it('keeps neither the password nor the code after a login', async () => {
    const user = userEvent.setup()
    const { emitted } = setup(() => answer(200, { login: 'alice@example.com' }))

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Log in' }))

    await waitFor(() => expect(emitted().success).toHaveLength(1))
    expect(screen.getByLabelText(/^Password/)).toHaveValue('')
    expect(screen.getByLabelText(/^Code from/)).toHaveValue('')
    expect(screen.getByLabelText(/^Login/)).toHaveValue('alice@example.com')
  })

  it('says one thing for a refused login and keeps what was typed', async () => {
    const user = userEvent.setup()
    const { emitted } = setup(() => failure(401, 'invalid_credentials'))

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Log in' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'The login, the password or the code is not correct.',
    )
    // The server's own English text is never shown, and no field is blamed.
    expect(screen.queryByText('An English server text.')).not.toBeInTheDocument()
    expect(screen.getByLabelText(/^Login/)).not.toHaveAttribute('aria-invalid')
    expect(screen.getByLabelText(/^Login/)).toHaveValue('alice@example.com')
    expect(screen.getByLabelText(/^Password/)).toHaveValue('a fake password for tests')
    expect(emitted().success).toBeUndefined()
  })

  it.each([
    [503, 'unavailable', 'The server is busy. Please try again in a moment.'],
    [429, 'too_many_requests', 'Too many attempts. Please wait a moment and try again.'],
    [403, 'permission_denied', 'The request was refused. Please reload the page and try again.'],
    [500, 'internal', 'Something went wrong. Please try again.'],
  ])('answers a %i in the visitor language', async (status, code, text) => {
    const user = userEvent.setup()
    setup(() => failure(status, code))

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Log in' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(text)
  })

  it('answers a dead network and shows the request id of a server failure', async () => {
    const user = userEvent.setup()
    const { fetchMock } = setup(() => Promise.reject(new TypeError('failed to fetch')))

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Log in' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(/No connection to the server/)

    fetchMock.mockResolvedValueOnce(
      answer(500, { error: { code: 'internal', message: 'internal error', request_id: 'req-42' } }),
    )
    await user.click(screen.getByRole('button', { name: 'Log in' }))
    expect(await screen.findByText('req-42')).toBeVisible()
  })

  it('is busy while the request runs, and sends it once', async () => {
    const user = userEvent.setup()
    let release: (r: Response) => void = () => {}
    const { fetchMock } = setup(
      () =>
        new Promise<Response>((resolve) => {
          release = resolve
        }),
    )

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Log in' }))

    const button = await screen.findByRole('button', { name: /Working/ })
    expect(button).toBeDisabled()
    expect(button).toHaveAttribute('aria-busy', 'true')
    expect(screen.getByLabelText(/^Login/)).toBeDisabled()
    expect(screen.getByLabelText(/^Password/)).toBeDisabled()

    // A second submit while the first runs sends nothing.
    await user.keyboard('{Enter}')
    expect(fetchMock).toHaveBeenCalledTimes(1)

    release(answer(200, { login: 'alice@example.com' }))
    await waitFor(() => expect(screen.getByLabelText(/^Login/)).toBeEnabled())
  })

  it('does not report a refused login as a lost session', async () => {
    const user = userEvent.setup()
    const onUnauthenticated = vi.fn()
    const fetchMock = vi
      .fn<typeof globalThis.fetch>()
      .mockResolvedValue(failure(401, 'invalid_credentials'))
    const client = createClient({ fetch: fetchMock, onUnauthenticated })
    render(GovueLoginForm, { props: { client } })

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Log in' }))

    expect(await screen.findByRole('alert')).toBeVisible()
    expect(onUnauthenticated).not.toHaveBeenCalled()
  })

  it('is disabled as a whole when asked to', () => {
    setup(() => answer(200, { login: 'x' }), { disabled: true })

    expect(screen.getByLabelText(/^Login/)).toBeDisabled()
    expect(screen.getByLabelText(/^Password/)).toBeDisabled()
    expect(screen.getByLabelText(/^Code from/)).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Log in' })).toBeDisabled()
  })

  it('posts to the path it is given', async () => {
    const user = userEvent.setup()
    const { fetchMock } = setup(() => answer(200, { login: 'x' }), { path: '/auth/in' })

    await fill(user)
    await user.click(screen.getByRole('button', { name: 'Log in' }))

    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    expect(fetchMock.mock.calls[0][0]).toBe('/api/v1/auth/in')
  })

  it('speaks German when the language layer says so', () => {
    const client = createClient({ fetch: vi.fn() as unknown as typeof globalThis.fetch })
    render(GovueLoginForm, {
      props: { client },
      global: { plugins: [createGovueI18n({ locale: 'de', detect: false })] },
    })

    expect(screen.getByRole('form', { name: 'Anmelden' })).toBeVisible()
    expect(screen.getByLabelText(/^Passwort/)).toBeVisible()
    expect(screen.getByLabelText(/^Code aus/)).toBeVisible()
  })
})
