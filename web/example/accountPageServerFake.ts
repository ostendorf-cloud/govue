// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

/**
 * A fake of the routes of the Go account/page package for tests and for the
 * example site, written from docs/concepts/account-page.md and from
 * account/handlers.go and account/page/handlers.go:
 *
 * - `GET info` answers login, password, has_password, email, delete and oidc.
 * - `POST password` is account.Handlers.ChangePassword: a wrong current
 *   password is 403 invalid_credentials, a short new one is 400 with the
 *   detail `new_password: too_short`, a good one is 200 with
 *   password_changed and sessions_ended, and every session ends.
 * - `POST email` is always 202 for a good password, whatever the address.
 * - `POST email/confirm` and `POST delete/revoke` take `{token}` and need no
 *   session. A token works once, and every other is `token_invalid`.
 * - `POST oidc/link` answers `{redirect}`.
 * - `POST oidc/unlink` is page.Handlers.OIDCUnlink: it takes `{id,
 *   current_password}`, answers 404 `not_found` when the info answer has no
 *   `oidc.unlink`, 403 `invalid_credentials` for a wrong password and for an
 *   account without one, 404 for an unknown id and 204 after it removed the
 *   link from `oidc.identities`. The 409 `last_sign_in_method` needs a race
 *   the 403 shadows, so a test makes it with `refuseNext`.
 * - `POST delete` queues the deletion: 200 with `due` and `sessions_ended`.
 *
 * Every route but the two with a token answers 401 once the session has
 * ended, and every body is decoded with unknown fields refused. The Go routes
 * for the mail change, the OIDC link and the deletion are written by other
 * changes, so the status of `token_invalid` (400) and the body key `token`
 * are this fake's reading of the concept, not a proof. It is a fake and
 * proves only itself.
 */

import type { AccountInfo } from '../src/api/account'

export interface FakeAccountOptions {
  /** The info answer. Missing fields are on, and the account has a password. */
  info?: Partial<AccountInfo>
  /** The password the account has. */
  password?: string
  /** The token a mail change link carries. Default `mail-token`. */
  mailToken?: string
  /** The token a deletion notice carries. Default `revoke-token`. */
  revokeToken?: string
  /** The clock in milliseconds. Default Date.now. */
  now?: () => number
  /** The grace period in days. Default 7. */
  graceDays?: number
  /** The `sessions_ended` of the answers. Default true. */
  sessionsEnded?: boolean
  /** The provider address `POST oidc/link` answers with. */
  redirect?: string
  /**
   * Another path for a route, as the `path` props of the components set one:
   * `{ password: '/profile/pw' }`. The base URL of the client stays in front.
   */
  paths?: Partial<Record<AccountRoute, string>>
}

const ROUTES = [
  'info',
  'password',
  'email/confirm',
  'email',
  'oidc/link',
  'oidc/unlink',
  'delete/revoke',
  'delete',
] as const

export type AccountRoute = (typeof ROUTES)[number]

export interface FakeAccountRequest {
  url: string
  method: string
  headers: Record<string, string>
  /** The parsed JSON body, undefined when there is none. */
  body: unknown
}

export const FAKE_PASSWORD = 'correct horse battery staple'
export const FAKE_NEW_PASSWORD = 'a much longer new password'

function json(status: number, body: unknown, headers: Record<string, string> = {}): Response {
  return new Response(body === undefined ? null : JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json', ...headers },
  })
}

/** refusal is api.WriteError: one object under "error". */
export function accountRefusal(
  status: number,
  code: string,
  message = 'An English server text.',
  details?: Record<string, string>,
  headers?: Record<string, string>,
): Response {
  return json(status, { error: { code, message, ...(details ? { details } : {}) } }, headers)
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

export class FakeAccountServer {
  readonly requests: FakeAccountRequest[] = []
  info: AccountInfo
  password: string
  /** False once a password change or a deletion ended the sessions. */
  signedIn = true
  /** The login the account has after a confirmed mail change. */
  pendingLogin: string | undefined
  login: string
  deletionDue: string | undefined
  private mailToken: string | undefined
  private revokeToken: string | undefined
  private forced: Array<() => Response> = []
  private readonly now: () => number
  private readonly graceDays: number
  private readonly sessionsEnded: boolean
  private readonly redirect: string
  private readonly paths: Partial<Record<AccountRoute, string>>

  constructor(options: FakeAccountOptions = {}) {
    this.paths = options.paths ?? {}
    this.info = {
      login: 'alice@example.com',
      password: true,
      has_password: true,
      email: true,
      delete: true,
      oidc: { enabled: true, linked: false },
      ...options.info,
    }
    this.login = this.info.login
    this.password = options.password ?? FAKE_PASSWORD
    this.mailToken = options.mailToken ?? 'mail-token'
    this.revokeToken = options.revokeToken ?? 'revoke-token'
    this.now = options.now ?? Date.now
    this.graceDays = options.graceDays ?? 7
    this.sessionsEnded = options.sessionsEnded ?? true
    this.redirect = options.redirect ?? 'https://idp.example.test/authorize?state=abc'
  }

  /** The POST requests. */
  get posts(): FakeAccountRequest[] {
    return this.requests.filter((r) => r.method === 'POST')
  }

  /** The requests of one route, by the end of its path. */
  to(route: string): FakeAccountRequest[] {
    return this.requests.filter((r) => new URL(r.url, 'https://x.test').pathname.endsWith(route))
  }

  /** Answers the next request with this response instead of handling it. */
  refuseNext(make: () => Response): void {
    this.forced.push(make)
  }

  /** The fetch of createClient. */
  readonly fetch = (input: RequestInfo | URL, init?: RequestInit): Promise<Response> => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
    const headers = (init?.headers ?? {}) as Record<string, string>
    const method = init?.method ?? 'GET'
    const raw = typeof init?.body === 'string' ? init.body : undefined
    let body: unknown
    if (raw !== undefined) {
      try {
        body = JSON.parse(raw)
      } catch {
        body = raw
      }
    }
    this.requests.push({ url, method, headers, body })

    const forced = this.forced.shift()
    if (forced) {
      return Promise.resolve(forced())
    }
    return Promise.resolve(this.handle(new URL(url, 'https://x.test').pathname, method, body))
  }

  private handle(path: string, method: string, body: unknown): Response {
    const route = this.routeOf(path)
    if (route === 'info') {
      return method === 'GET' ? this.session(() => json(200, this.info)) : this.refusalOf405()
    }
    if (method !== 'POST') {
      return this.refusalOf405()
    }
    switch (route) {
      case 'password':
        return this.session(() => this.changePassword(body))
      case 'email':
        return this.session(() => this.requestEmail(body))
      case 'oidc/link':
        return this.session(() => json(200, { redirect: this.redirect }))
      case 'oidc/unlink':
        return this.session(() => this.unlinkIdentity(body))
      case 'delete':
        return this.session(() => this.queueDeletion(body))
      case 'email/confirm':
        return this.takeToken(body, 'mail')
      case 'delete/revoke':
        return this.takeToken(body, 'revoke')
      default:
        return accountRefusal(404, 'not_found')
    }
  }

  /** The route a path names: its default `/account/<route>`, or the override. */
  private routeOf(path: string): string {
    for (const route of ROUTES) {
      if (path.endsWith(this.paths[route] ?? `/account/${route}`)) {
        return route
      }
    }
    return ''
  }

  private refusalOf405(): Response {
    return accountRefusal(405, 'invalid_argument')
  }

  private session(next: () => Response): Response {
    return this.signedIn ? next() : accountRefusal(401, 'unauthenticated')
  }

  /** strict decodes a body with exactly these keys, or answers 400. */
  private strict(body: unknown, keys: string[]): Record<string, string> | Response {
    if (!isObject(body) || Object.keys(body).some((key) => !keys.includes(key))) {
      return accountRefusal(400, 'invalid_argument')
    }
    const out: Record<string, string> = {}
    for (const key of keys) {
      if (typeof body[key] !== 'string') {
        return accountRefusal(400, 'invalid_argument')
      }
      out[key] = body[key]
    }
    return out
  }

  private changePassword(body: unknown): Response {
    const fields = this.strict(body, ['current_password', 'new_password'])
    if (fields instanceof Response) {
      return fields
    }
    if (fields.current_password !== this.password) {
      return accountRefusal(403, 'invalid_credentials')
    }
    if ([...fields.new_password].length < 12) {
      return accountRefusal(400, 'invalid_argument', 'Invalid.', { new_password: 'too_short' })
    }
    this.password = fields.new_password
    this.signedIn = false
    return json(200, { password_changed: true, sessions_ended: this.sessionsEnded })
  }

  private requestEmail(body: unknown): Response {
    const fields = this.strict(body, ['current_password', 'new_email'])
    if (fields instanceof Response) {
      return fields
    }
    if (fields.current_password !== this.password) {
      return accountRefusal(403, 'invalid_credentials')
    }
    if (!fields.new_email.includes('@')) {
      return accountRefusal(400, 'invalid_argument', 'Invalid.', { new_email: 'invalid' })
    }
    this.pendingLogin = fields.new_email
    return new Response(null, { status: 202 })
  }

  private unlinkIdentity(body: unknown): Response {
    if (this.info.oidc.unlink !== true) {
      return accountRefusal(404, 'not_found')
    }
    const fields = this.strict(body, ['id', 'current_password'])
    if (fields instanceof Response) {
      return fields
    }
    // The same answer for a wrong password and for no password at all.
    if (!this.info.has_password || fields.current_password !== this.password) {
      return accountRefusal(403, 'invalid_credentials')
    }
    const list = this.info.oidc.identities ?? []
    if (!list.some((item) => item.id === fields.id)) {
      return accountRefusal(404, 'not_found')
    }
    const rest = list.filter((item) => item.id !== fields.id)
    this.info = {
      ...this.info,
      oidc: { ...this.info.oidc, identities: rest, linked: rest.length > 0 },
    }
    return new Response(null, { status: 204 })
  }

  private queueDeletion(body: unknown): Response {
    const fields = this.strict(body, ['current_password'])
    if (fields instanceof Response) {
      return fields
    }
    if (fields.current_password !== this.password) {
      return accountRefusal(403, 'invalid_credentials')
    }
    const due = new Date(this.now() + this.graceDays * 24 * 3600 * 1000).toISOString()
    this.deletionDue = due
    this.signedIn = false
    return json(200, { due, sessions_ended: this.sessionsEnded })
  }

  private takeToken(body: unknown, kind: 'mail' | 'revoke'): Response {
    const fields = this.strict(body, ['token'])
    if (fields instanceof Response) {
      return fields
    }
    const expected = kind === 'mail' ? this.mailToken : this.revokeToken
    if (expected === undefined || fields.token !== expected) {
      return accountRefusal(400, 'token_invalid')
    }
    // Single use, as Take and ClearDeletion are.
    if (kind === 'mail') {
      this.mailToken = undefined
      if (this.pendingLogin) {
        this.login = this.pendingLogin
      }
      return new Response(null, { status: 200 })
    }
    this.revokeToken = undefined
    this.deletionDue = undefined
    return json(200, { sessions_ended: this.sessionsEnded })
  }
}
