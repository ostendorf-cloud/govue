// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

/**
 * A fake of the two step login routes of the Go account and passkey packages
 * for tests, written from account/twostep_handlers.go and
 * passkey/secondfactor.go:
 *
 * - `POST account/login/password` takes `{login, password}`. A wrong
 *   password is 401 `invalid_credentials`. A right one of an account with no
 *   second factor is 403 `no_second_factor`, unless `allowPasswordOnly`
 *   signs it in. Otherwise it starts a pending login and answers
 *   `{second_step: true, totp, passkey}`.
 * - `POST account/login/totp` and `login/recovery` take `{code}`. Without a
 *   pending login, or with a wrong code, they answer the one 401. A wrong
 *   code costs one of five attempts, and the last one ends the pending login.
 *   A recovery code is used up by its first use and is normalised like the
 *   server does: upper case, `-` and space dropped. Without `recoveryCodes`
 *   the recovery routes are 404.
 * - `POST account/passkeys/second-factor/begin` and `finish` need a pending
 *   login. Finish takes `{credential}` and accepts the credential whose id is
 *   `passkeyCredentialId`.
 * - `POST account/recovery-codes` takes `{password}`, needs a session and
 *   answers a new set of ten codes, which replaces the old one.
 *
 * The pending login cookie is not simulated: the fake holds one pending
 * login. Every body is decoded with unknown fields refused. It is a fake and
 * proves only itself.
 */

export interface FakeTwoStepOptions {
  login?: string
  password?: string
  /** The TOTP code that passes. Absent: the account has no TOTP. */
  totpCode?: string
  /** The account holds a passkey. */
  passkey?: boolean
  /** The recovery codes the account holds. Absent: no recovery store. */
  recoveryCodes?: string[]
  /** Sign in on the password alone when there is no second factor. */
  allowPasswordOnly?: boolean
  /** The session the recovery codes route needs. Default false. */
  signedIn?: boolean
}

export interface FakeTwoStepRequest {
  url: string
  method: string
  headers: Record<string, string>
  body: unknown
}

/** The id of the credential the fake accepts as the passkey. */
export const PASSKEY_CREDENTIAL_ID = 'fake-passkey-credential'

const ATTEMPTS = 5

export class FakeTwoStepServer {
  readonly requests: FakeTwoStepRequest[] = []
  /** The recovery codes the account holds now. */
  recoveryCodes: string[] | undefined
  pending = false
  attemptsLeft = ATTEMPTS
  signedIn: boolean
  private generation = 0

  constructor(private readonly options: FakeTwoStepOptions = {}) {
    this.recoveryCodes = options.recoveryCodes ? [...options.recoveryCodes] : undefined
    this.signedIn = options.signedIn ?? false
  }

  private get login(): string {
    return this.options.login ?? 'alice@example.com'
  }

  readonly fetch = (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
    const method = init?.method ?? 'GET'
    const headers: Record<string, string> = {}
    new Headers(init?.headers).forEach((value, name) => {
      headers[name] = value
    })
    const raw = typeof init?.body === 'string' ? init.body : undefined
    const body: unknown = raw === undefined ? undefined : JSON.parse(raw)
    this.requests.push({ url, method, headers, body })
    return Promise.resolve(this.route(url.replace(/^\/api\/v1/, ''), method, body))
  }

  private route(path: string, method: string, body: unknown): Response {
    if (method !== 'POST') {
      return failure(405, 'method_not_allowed')
    }
    switch (path) {
      case '/account/login/password':
        return this.password(body)
      case '/account/login/totp':
        return this.code(body, 'totp')
      case '/account/login/recovery':
        return this.recoveryCodes === undefined
          ? failure(404, 'not_found')
          : this.code(body, 'recovery')
      case '/account/recovery-codes':
        return this.recoveryCodes === undefined ? failure(404, 'not_found') : this.replace(body)
      case '/account/passkeys/second-factor/begin':
        return this.passkeyBegin()
      case '/account/passkeys/second-factor/finish':
        return this.passkeyFinish(body)
      default:
        return failure(404, 'not_found')
    }
  }

  private password(body: unknown): Response {
    const fields = strict(body, ['login', 'password'])
    if (!fields) {
      return failure(400, 'invalid_argument')
    }
    if (
      fields.login !== this.login ||
      fields.password !== (this.options.password ?? 'right-password')
    ) {
      return failure(401, 'invalid_credentials')
    }
    const totp = this.options.totpCode !== undefined
    const passkey = this.options.passkey === true
    if (!totp && !passkey) {
      if (this.options.allowPasswordOnly) {
        this.signedIn = true
        return ok({ login: this.login, second_step: false, totp: false, passkey: false })
      }
      return failure(403, 'no_second_factor')
    }
    this.pending = true
    this.attemptsLeft = ATTEMPTS
    return ok({ second_step: true, totp, passkey })
  }

  private code(body: unknown, step: 'totp' | 'recovery'): Response {
    const fields = strict(body, ['code'])
    if (!fields) {
      return failure(400, 'invalid_argument')
    }
    if (!this.pending) {
      return failure(401, 'invalid_credentials')
    }
    const given = fields.code ?? ''
    if (step === 'totp') {
      if (this.options.totpCode !== undefined && given === this.options.totpCode) {
        return this.finish({ login: this.login })
      }
      return this.refuse()
    }
    const normal = given.toUpperCase().replace(/[- ]/g, '')
    const codes = this.recoveryCodes ?? []
    const index = codes.indexOf(normal)
    if (index === -1) {
      return this.refuse()
    }
    codes.splice(index, 1)
    return this.finish({ login: this.login, recovery_codes_left: codes.length })
  }

  private replace(body: unknown): Response {
    const fields = strict(body, ['password'])
    if (!fields) {
      return failure(400, 'invalid_argument')
    }
    if (!this.signedIn) {
      return failure(401, 'unauthenticated')
    }
    if (fields.password !== (this.options.password ?? 'right-password')) {
      return failure(403, 'invalid_credentials')
    }
    this.generation++
    // Only base32 characters, A-Z and 2-7, as a real code holds. The set and
    // the index are written as one letter each, so every code is unique.
    const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'
    const set = alphabet[this.generation % alphabet.length]
    this.recoveryCodes = Array.from(
      { length: 10 },
      (_, i) => `NEWSET${set}${alphabet[i]}ABCDEFGH`,
    )
    // The real shape of account/recovery.go: four groups of four joined by '-'.
    // The store holds the plain form, which a login normalises to.
    return ok({ codes: this.recoveryCodes.map((code) => (code.match(/.{4}/g) ?? []).join('-')) })
  }

  private passkeyBegin(): Response {
    if (!this.pending || this.options.passkey !== true) {
      return failure(401, 'invalid_credentials')
    }
    return ok({ public_key: { challenge: 'FAKE-SECOND-FACTOR-CHALLENGE' } })
  }

  private passkeyFinish(body: unknown): Response {
    if (!this.pending || typeof body !== 'object' || body === null || !('credential' in body)) {
      return failure(401, 'invalid_credentials')
    }
    const credential = (body as { credential: { id?: unknown } }).credential
    if (credential?.id === PASSKEY_CREDENTIAL_ID) {
      return this.finish({ login: this.login })
    }
    return this.refuse()
  }

  /** A wrong second step: one attempt less, and the last one ends the login. */
  private refuse(): Response {
    this.attemptsLeft--
    if (this.attemptsLeft <= 0) {
      this.pending = false
    }
    return failure(401, 'invalid_credentials')
  }

  private finish(result: Record<string, unknown>): Response {
    this.pending = false
    this.signedIn = true
    return ok(result)
  }
}

function strict(body: unknown, keys: string[]): Record<string, string> | undefined {
  if (typeof body !== 'object' || body === null) {
    return undefined
  }
  const out: Record<string, string> = {}
  for (const [key, value] of Object.entries(body)) {
    if (!keys.includes(key) || typeof value !== 'string') {
      return undefined
    }
    out[key] = value
  }
  return out
}

function ok(body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  })
}

function failure(status: number, code: string): Response {
  return new Response(JSON.stringify({ error: { code, message: 'An English server text.' } }), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}
