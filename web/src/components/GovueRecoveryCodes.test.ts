// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import userEvent from '@testing-library/user-event'
import { render, screen, waitFor } from '@testing-library/vue'
import { describe, expect, it, vi } from 'vitest'

import { FakeTwoStepServer } from '../../example/twoStepServerFake'
import { createClient, type ApiClient } from '../api/client'
import { createGovueI18n } from '../i18n/plugin'
import GovueRecoveryCodes from './GovueRecoveryCodes.vue'

function setup(options = {}) {
  const server = new FakeTwoStepServer({
    recoveryCodes: ['ABCDEFGHJKLMNPQR'],
    signedIn: true,
    ...options,
  })
  const client = createClient({ fetch: server.fetch })
  const view = render(GovueRecoveryCodes, { props: { client } })
  return { server, ...view }
}

async function generate(user: ReturnType<typeof userEvent.setup>, password = 'right-password') {
  await user.type(screen.getByLabelText(/^Current password/), password)
  await user.click(screen.getByRole('button', { name: 'Create new codes' }))
}

describe('GovueRecoveryCodes', () => {
  it('shows ten codes in groups of four after the password', async () => {
    const user = userEvent.setup()
    const { server, emitted } = setup()

    await generate(user)

    const list = await screen.findByRole('list', { name: 'Recovery codes' })
    const items = list.querySelectorAll('li')
    expect(items).toHaveLength(10)
    // The server sends ABCD-EFGH-IJKL-MNOP, and the page shows that one form.
    expect(items[0].textContent).toBe('NEWS-ET10-0ABC-DEFG')
    expect(items[9].textContent).toBe('NEWS-ET10-9ABC-DEFG')
    for (const item of items) {
      expect(item.textContent).toMatch(/^[A-Z0-9]{4}(-[A-Z0-9]{4}){3}$/)
    }
    expect(server.requests[0].url).toBe('/api/v1/account/recovery-codes')
    expect(server.requests[0].body).toEqual({ password: 'right-password' })
    // The event carries no code.
    expect(emitted().generated).toEqual([[]])
  })

  it('drops the codes once they are saved and does not bring them back', async () => {
    const user = userEvent.setup()
    const { emitted } = setup()

    await generate(user)
    await screen.findByRole('list', { name: 'Recovery codes' })
    await user.click(screen.getByRole('button', { name: 'I have saved the codes' }))

    expect(screen.queryByRole('list')).not.toBeInTheDocument()
    expect(document.body.textContent).not.toMatch(/NEWS/)
    expect(emitted().done).toHaveLength(1)
    expect(screen.getByLabelText(/^Current password/)).toHaveValue('')
  })

  it('drops the codes when the component is unmounted', async () => {
    const user = userEvent.setup()
    const { unmount } = setup()

    await generate(user)
    await screen.findByRole('list', { name: 'Recovery codes' })
    unmount()

    expect(document.body.textContent).not.toMatch(/NEWS/)
    expect(screen.queryByRole('list')).not.toBeInTheDocument()
  })

  it('shows one form for a code sent with spaces or without dashes', async () => {
    const user = userEvent.setup()
    const client = createClient({
      fetch: () =>
        Promise.resolve(
          new Response(JSON.stringify({ codes: ['abcd efgh ijkl mnop', 'ABCDEFGHIJKLMNOP'] }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        ),
    })
    render(GovueRecoveryCodes, { props: { client } })

    await generate(user)

    const items = (await screen.findByRole('list', { name: 'Recovery codes' })).querySelectorAll(
      'li',
    )
    expect(items[0].textContent).toBe('abcd-efgh-ijkl-mnop')
    expect(items[1].textContent).toBe('ABCD-EFGH-IJKL-MNOP')
  })

  it('keeps no code in the address, the storage or an event', async () => {
    const user = userEvent.setup()
    const { server, emitted } = setup()

    await generate(user)
    await screen.findByRole('list', { name: 'Recovery codes' })

    expect(server.requests.every((entry) => !entry.url.includes('NEWS'))).toBe(true)
    expect(JSON.stringify(emitted())).not.toContain('NEWS')
    expect(JSON.stringify({ ...localStorage })).not.toContain('NEWS')
    expect(JSON.stringify({ ...sessionStorage })).not.toContain('NEWS')
  })

  it('says the password is wrong and shows no code', async () => {
    const user = userEvent.setup()
    setup()

    await generate(user, 'wrong-password')

    expect(await screen.findByText('The current password is not correct.')).toBeVisible()
    expect(screen.queryByRole('list')).not.toBeInTheDocument()
  })

  it('names a route the server does not mount', async () => {
    const user = userEvent.setup()
    setup({ recoveryCodes: undefined })

    await generate(user)

    expect(await screen.findByRole('alert')).toHaveTextContent(/not available/i)
  })

  it('shows how many codes are left', () => {
    const client = createClient({ fetch: vi.fn() })
    render(GovueRecoveryCodes, { props: { client, left: 3 } })

    expect(screen.getByText(/3/)).toBeVisible()
  })

  it('renders nothing for a bearer client', () => {
    const base = createClient({ fetch: vi.fn() })
    const bearer = { ...base, signIn: vi.fn(), signOut: vi.fn() } as unknown as ApiClient
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})

    const { container } = render(GovueRecoveryCodes, { props: { client: bearer } })

    expect(container.querySelector('form')).toBeNull()
    expect(screen.queryByRole('button')).not.toBeInTheDocument()
    warn.mockRestore()
  })

  it('works in formal German', async () => {
    const server = new FakeTwoStepServer({ recoveryCodes: ['A'], signedIn: true })
    const client = createClient({ fetch: server.fetch })
    render(GovueRecoveryCodes, {
      props: { client },
      global: { plugins: [createGovueI18n({ locale: 'de', formality: 'formal' })] },
    })

    await waitFor(() => expect(screen.getByRole('form')).toBeVisible())
  })
})
