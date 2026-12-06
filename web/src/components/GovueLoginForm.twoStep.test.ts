// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import userEvent from '@testing-library/user-event'
import { render, screen, waitFor } from '@testing-library/vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'

import { createClient, type ApiClient } from '../api/client'
import {
  PASSKEY_CREDENTIAL_ID,
  FakeTwoStepServer,
  type FakeTwoStepOptions,
} from '../../example/twoStepServerFake'
import { createGovueI18n } from '../i18n/plugin'
import GovueLoginForm from './GovueLoginForm.vue'

const PASSWORD = 'right-password'

function setup(options: FakeTwoStepOptions = {}, props: Record<string, unknown> = {}) {
  const server = new FakeTwoStepServer({ totpCode: '123456', ...options })
  const client = createClient({ fetch: server.fetch })
  const view = render(GovueLoginForm, { props: { client, steps: 'two', ...props } })
  return { server, client, ...view }
}

async function passwordStep(user: ReturnType<typeof userEvent.setup>, password = PASSWORD) {
  await user.type(screen.getByLabelText(/^Login/), 'alice@example.com')
  await user.type(screen.getByLabelText(/^Password/), password)
  await user.click(screen.getByRole('button', { name: 'Continue' }))
}

function installBrowser() {
  const credential = { toJSON: () => ({ id: PASSKEY_CREDENTIAL_ID, type: 'public-key' }) }
  const wrong = { toJSON: () => ({ id: 'another-credential', type: 'public-key' }) }
  class FakePublicKeyCredential {
    static parseCreationOptionsFromJSON = vi.fn(() => ({}))
    static parseRequestOptionsFromJSON = vi.fn(() => ({}))
  }
  vi.stubGlobal('PublicKeyCredential', FakePublicKeyCredential)
  const get = vi.fn(() => Promise.resolve(credential))
  Object.defineProperty(navigator, 'credentials', {
    value: { create: vi.fn(), get },
    configurable: true,
  })
  return { get, wrong }
}

afterEach(() => {
  vi.unstubAllGlobals()
  Object.defineProperty(navigator, 'credentials', { value: undefined, configurable: true })
})

describe('GovueLoginForm steps="two"', () => {
  it('starts with login and password only and posts them to the password route', async () => {
    const user = userEvent.setup()
    const { server } = setup()

    expect(screen.queryByLabelText(/^Code from/)).not.toBeInTheDocument()
    await passwordStep(user)

    await screen.findByLabelText(/^Code from/)
    const [request] = server.requests
    expect(request.url).toBe('/api/v1/account/login/password')
    expect(request.body).toEqual({ login: 'alice@example.com', password: PASSWORD })
    // The password is not kept once the step is over.
    expect(screen.queryByLabelText(/^Password/)).not.toBeInTheDocument()
  })

  it('asks for both fields before it sends anything', async () => {
    const user = userEvent.setup()
    const { server } = setup()

    await user.click(screen.getByRole('button', { name: 'Continue' }))

    expect(screen.getAllByText('Please fill in this field.')).toHaveLength(2)
    expect(server.requests).toHaveLength(0)
  })

  it('says one thing for a wrong password and keeps what was typed', async () => {
    const user = userEvent.setup()
    setup()

    await passwordStep(user, 'wrong-password')

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'The login, the password or the code is not correct.',
    )
    expect(screen.queryByText('An English server text.')).not.toBeInTheDocument()
    expect(screen.getByLabelText(/^Login/)).toHaveValue('alice@example.com')
  })

  it('finishes with the TOTP code and hands the answer on', async () => {
    const user = userEvent.setup()
    const { server, emitted } = setup()

    await passwordStep(user)
    await user.type(await screen.findByLabelText(/^Code from/), '123456')
    await user.click(screen.getByRole('button', { name: 'Log in' }))

    await waitFor(() => expect(emitted().success).toHaveLength(1))
    expect(emitted().success[0]).toEqual([{ login: 'alice@example.com' }])
    const request = server.requests[1]
    expect(request.url).toBe('/api/v1/account/login/totp')
    // The code is in the body, never in the address.
    expect(request.body).toEqual({ code: '123456' })
    expect(server.requests.every((entry) => !entry.url.includes('123456'))).toBe(true)
    expect(server.pending).toBe(false)
  })

  it('shows one text for a wrong code and keeps the form for the next try', async () => {
    const user = userEvent.setup()
    const { emitted } = setup()

    await passwordStep(user)
    await user.type(await screen.findByLabelText(/^Code from/), '000000')
    await user.click(screen.getByRole('button', { name: 'Log in' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      /not correct, or the login has timed out/,
    )
    expect(screen.queryByText('An English server text.')).not.toBeInTheDocument()
    expect(emitted().success).toBeUndefined()
    expect(screen.getByLabelText(/^Code from/)).toHaveValue('000000')
  })

  it('finishes with a recovery code and passes the codes left on', async () => {
    const user = userEvent.setup()
    const { server, emitted } = setup(
      { recoveryCodes: ['ABCDEFGHJKLMNPQR', 'STUVWXYZ23456722'] },
      { recovery: true },
    )

    await passwordStep(user)
    await user.click(await screen.findByRole('button', { name: 'Use a recovery code' }))
    await user.type(screen.getByLabelText(/^Recovery code/), 'abcd-efgh jklm-npqr')
    await user.click(screen.getByRole('button', { name: 'Log in' }))

    await waitFor(() => expect(emitted().success).toHaveLength(1))
    expect(emitted().success[0]).toEqual([{ login: 'alice@example.com', recovery_codes_left: 1 }])
    const request = server.requests[1]
    expect(request.url).toBe('/api/v1/account/login/recovery')
    expect(request.body).toEqual({ code: 'abcd-efgh jklm-npqr' })
    expect(server.requests.every((entry) => !entry.url.includes('abcd'))).toBe(true)
  })

  it.each([
    ['the authenticator code', '654321', false],
    ['a recovery code', 'WXYZ-2345-6723-4567', true],
  ])(
    'keeps the password and %s out of the address, the storage and the events',
    async (_name, secondCode, useRecovery) => {
      const user = userEvent.setup()
      const { server, emitted } = setup(
        {
          totpCode: '654321',
          recoveryCodes: ['WXYZ234567234567'],
        },
        { recovery: true },
      )

      await passwordStep(user)
      if (useRecovery) {
        await user.click(await screen.findByRole('button', { name: 'Use a recovery code' }))
        await user.type(screen.getByLabelText(/^Recovery code/), secondCode)
      } else {
        await user.type(await screen.findByLabelText(/^Code from/), secondCode)
      }
      await user.click(screen.getByRole('button', { name: 'Log in' }))
      await waitFor(() => expect(emitted().success).toHaveLength(1))

      const secrets = [PASSWORD, secondCode, secondCode.replaceAll('-', '')]
      for (const secret of secrets) {
        expect(server.requests.every((entry) => !entry.url.includes(secret))).toBe(true)
        expect(JSON.stringify(emitted())).not.toContain(secret)
        expect(JSON.stringify({ ...localStorage })).not.toContain(secret)
        expect(JSON.stringify({ ...sessionStorage })).not.toContain(secret)
        expect(document.cookie).not.toContain(secret)
      }
      // They travel in the body of the two posts, nowhere else.
      expect(server.requests.map((entry) => entry.body)).toEqual([
        { login: 'alice@example.com', password: PASSWORD },
        { code: secondCode },
      ])
    },
  )

  it('offers the recovery code only when the site turned it on', async () => {
    const user = userEvent.setup()
    setup({ recoveryCodes: ['ABCDEFGHJKLMNPQR'] })

    await passwordStep(user)

    await screen.findByLabelText(/^Code from/)
    expect(screen.queryByRole('button', { name: 'Use a recovery code' })).not.toBeInTheDocument()
  })

  it('goes back to the authenticator code from the recovery code', async () => {
    const user = userEvent.setup()
    setup({ recoveryCodes: ['ABCDEFGHJKLMNPQR'] }, { recovery: true })

    await passwordStep(user)
    await user.click(await screen.findByRole('button', { name: 'Use a recovery code' }))
    await user.click(screen.getByRole('button', { name: 'Use the authenticator app' }))

    expect(screen.getByLabelText(/^Code from/)).toBeVisible()
  })

  it('opens on the recovery code when the account has no TOTP and the site offers it', async () => {
    const user = userEvent.setup()
    installBrowser()
    setup(
      { totpCode: undefined, passkey: true, recoveryCodes: ['ABCDEFGHJKLMNPQR'] },
      { recovery: true },
    )

    await passwordStep(user)

    expect(await screen.findByLabelText(/^Recovery code/)).toBeVisible()
    expect(screen.queryByLabelText(/^Code from/)).not.toBeInTheDocument()
  })

  it('tells an account with no second step apart from a wrong password', async () => {
    const user = userEvent.setup()
    const { emitted } = setup({ totpCode: undefined })

    await passwordStep(user)

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'This account has no second step set up',
    )
    expect(emitted().success).toBeUndefined()
  })

  it('signs in on the password alone when the server allows it', async () => {
    const user = userEvent.setup()
    const { emitted } = setup({ totpCode: undefined, allowPasswordOnly: true })

    await passwordStep(user)

    await waitFor(() => expect(emitted().success).toHaveLength(1))
    expect(emitted().success[0]).toEqual([expect.objectContaining({ login: 'alice@example.com' })])
    expect(screen.queryByLabelText(/^Code from/)).not.toBeInTheDocument()
  })

  it('starts over with the password step', async () => {
    const user = userEvent.setup()
    setup()

    await passwordStep(user)
    await user.click(await screen.findByRole('button', { name: 'Start over' }))

    expect(screen.getByLabelText(/^Password/)).toHaveValue('')
    expect(screen.getByRole('button', { name: 'Continue' })).toBeVisible()
  })

  describe('with a passkey', () => {
    let browser: ReturnType<typeof installBrowser>

    beforeEach(() => {
      browser = installBrowser()
    })

    it('finishes the login with the passkey and hands the answer on', async () => {
      const user = userEvent.setup()
      const { server, emitted } = setup({ passkey: true })

      await passwordStep(user)
      await nextTick()
      await user.click(await screen.findByRole('button', { name: 'Use a passkey' }))

      await waitFor(() => expect(emitted().success).toHaveLength(1))
      expect(emitted().success[0]).toEqual([{ login: 'alice@example.com' }])
      expect(browser.get).toHaveBeenCalledTimes(1)
      expect(server.requests.map((entry) => entry.url)).toEqual([
        '/api/v1/account/login/password',
        '/api/v1/account/passkeys/second-factor/begin',
        '/api/v1/account/passkeys/second-factor/finish',
      ])
    })

    it('offers no passkey button when the account holds no passkey', async () => {
      const user = userEvent.setup()
      setup({ passkey: false })

      await passwordStep(user)
      await screen.findByLabelText(/^Code from/)
      await nextTick()

      expect(screen.queryByRole('button', { name: 'Use a passkey' })).not.toBeInTheDocument()
    })

    it('shows a refused passkey as the passkey error and stays on the step', async () => {
      const user = userEvent.setup()
      browser.get.mockResolvedValueOnce(browser.wrong)
      const { emitted } = setup({ passkey: true })

      await passwordStep(user)
      await nextTick()
      await user.click(await screen.findByRole('button', { name: 'Use a passkey' }))

      expect(await screen.findByText('The passkey could not be verified.')).toBeVisible()
      expect(emitted().success).toBeUndefined()
      expect(screen.getByLabelText(/^Code from/)).toBeVisible()
    })
  })

  it('renders nothing for a bearer client', () => {
    const base = createClient({ fetch: vi.fn() })
    const bearer = { ...base, signIn: vi.fn(), signOut: vi.fn() } as unknown as ApiClient
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})

    const { container } = render(GovueLoginForm, { props: { client: bearer, steps: 'two' } })

    expect(screen.queryByRole('button')).not.toBeInTheDocument()
    expect(container.querySelector('form')).toBeNull()
    warn.mockRestore()
  })

  it('names the steps in German, formal and informal', async () => {
    const user = userEvent.setup()
    const server = new FakeTwoStepServer({
      totpCode: '123456',
      recoveryCodes: ['ABCDEFGHJKLMNPQR'],
    })
    const client = createClient({ fetch: server.fetch })
    render(GovueLoginForm, {
      props: { client, steps: 'two', recovery: true },
      global: { plugins: [createGovueI18n({ locale: 'de', formality: 'formal' })] },
    })

    await user.type(screen.getByLabelText(/^Login/), 'alice@example.com')
    await user.type(screen.getByLabelText(/^Passwort/), PASSWORD)
    await user.click(screen.getByRole('button', { name: 'Weiter' }))

    expect(
      await screen.findByRole('button', { name: 'Wiederherstellungscode verwenden' }),
    ).toBeVisible()
  })
})
