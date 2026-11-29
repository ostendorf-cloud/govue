// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { createClient } from './client'
import type { ApiError } from './errors'
import { ErrorCode } from './errors'

/** answer builds a Response the fake fetch hands back. */
function answer(status: number, body?: unknown, headers: Record<string, string> = {}): Response {
  const init: ResponseInit = { status, headers: { 'Content-Type': 'application/json', ...headers } }
  if (body === undefined) {
    return new Response(null, init)
  }
  return new Response(JSON.stringify(body), init)
}

/** errorBody is what the Go api package writes. */
function errorBody(code: string, message: string, extra: Record<string, unknown> = {}) {
  return { error: { code, message, ...extra } }
}

function pictureForm(): FormData {
  const form = new FormData()
  form.append('picture', new File(['lamp'], 'lamp.png', { type: 'image/png' }))
  return form
}

describe('client.upload', () => {
  let calls: Array<{ url: string; init: RequestInit }>
  let respond: (url: string, init: RequestInit) => Promise<Response>

  const fetchStub = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.href : input.url
    calls.push({ url, init: init ?? {} })
    return respond(url, init ?? {})
  }) as unknown as typeof globalThis.fetch

  beforeEach(() => {
    calls = []
    respond = () => Promise.resolve(answer(201, { id: 9 }))
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('posts the form as it is and decodes the answer', async () => {
    const form = pictureForm()
    const client = createClient({ fetch: fetchStub })

    const created = await client.upload<{ id: number }>('/wishes/7/picture', form)

    expect(created).toEqual({ id: 9 })
    expect(calls[0].url).toBe('/api/v1/wishes/7/picture')
    expect(calls[0].init.method).toBe('POST')
    // The same object: nothing turned it into JSON.
    expect(calls[0].init.body).toBe(form)
    expect(calls[0].init.credentials).toBe('same-origin')
    expect((calls[0].init.headers as Record<string, string>).Accept).toBe('application/json')
  })

  it('sets no Content-Type, so the browser can write the boundary', async () => {
    const client = createClient({ fetch: fetchStub })

    await client.upload('/wishes/7/picture', pictureForm(), {
      headers: { 'content-type': 'application/json', 'X-Other': 'kept' },
    })

    const headers = calls[0].init.headers as Record<string, string>
    expect(Object.keys(headers).map((name) => name.toLowerCase())).not.toContain('content-type')
    expect(headers['X-Other']).toBe('kept')
  })

  it('sends the CSRF token like a JSON call does', async () => {
    const client = createClient({ fetch: fetchStub, csrfToken: () => 'token-42' })

    await client.upload('/wishes/7/picture', pictureForm())

    expect((calls[0].init.headers as Record<string, string>)['X-CSRF-Token']).toBe('token-42')
  })

  it('sends no CSRF header when the app has no token', async () => {
    const client = createClient({ fetch: fetchStub, csrfToken: () => undefined })

    await client.upload('/wishes/7/picture', pictureForm())

    expect(calls[0].init.headers as Record<string, string>).not.toHaveProperty('X-CSRF-Token')
  })

  it('sends include credentials when configured for a cross-origin deployment', async () => {
    const client = createClient({ fetch: fetchStub, credentials: 'include' })

    await client.upload('/wishes/7/picture', pictureForm())

    expect(calls[0].init.credentials).toBe('include')
  })

  it('takes another method for a replacement', async () => {
    const client = createClient({ fetch: fetchStub, csrfToken: () => 'token-42' })

    await client.upload('/wishes/7/picture', pictureForm(), { method: 'PUT' })

    expect(calls[0].init.method).toBe('PUT')
    expect((calls[0].init.headers as Record<string, string>)['X-CSRF-Token']).toBe('token-42')
  })

  it('sends a file as the body, typed by the file', async () => {
    const file = new File(['lamp'], 'lamp.png', { type: 'image/png' })
    const client = createClient({ fetch: fetchStub })

    await client.upload('/wishes/7/picture', file)

    expect(calls[0].init.body).toBe(file)
    expect((calls[0].init.headers as Record<string, string>)['Content-Type']).toBe('image/png')
  })

  it('names no type for a blob that has none', async () => {
    const client = createClient({ fetch: fetchStub })

    await client.upload('/wishes/7/picture', new Blob(['lamp']), {
      headers: { 'Content-Type': 'application/json' },
    })

    expect(calls[0].init.headers as Record<string, string>).not.toHaveProperty('Content-Type')
  })

  it('refuses a body that is not a form or a file, and sends nothing', async () => {
    const client = createClient({ fetch: fetchStub })

    const refused = await client
      .upload('/wishes/7/picture', { picture: 'lamp' } as unknown as FormData)
      .catch((caught: unknown) => caught)

    expect(refused).toBeInstanceOf(TypeError)
    expect(calls).toHaveLength(0)
  })

  it('maps a field error to the details of the problem object', async () => {
    respond = () =>
      Promise.resolve(
        answer(
          400,
          errorBody('invalid_argument', 'The request is not valid.', {
            details: { picture: 'The picture is not an image.' },
            request_id: 'req-1',
          }),
        ),
      )
    const client = createClient({ fetch: fetchStub })

    const error = (await client
      .upload('/wishes/7/picture', pictureForm())
      .catch((caught: unknown) => caught)) as ApiError

    expect(error.name).toBe('ApiError')
    expect(error.status).toBe(400)
    expect(error.code).toBe(ErrorCode.invalidArgument)
    expect(error.details).toEqual({ picture: 'The picture is not an image.' })
    expect(error.requestId).toBe('req-1')
  })

  it('maps 413 to request_too_large', async () => {
    respond = () =>
      Promise.resolve(answer(413, errorBody('request_too_large', 'The upload is too large.')))
    const client = createClient({ fetch: fetchStub })

    const error = (await client
      .upload('/wishes/7/picture', pictureForm())
      .catch((caught: unknown) => caught)) as ApiError

    expect(error.status).toBe(413)
    expect(error.code).toBe(ErrorCode.requestTooLarge)
    expect(error.message).toBe('The upload is too large.')
  })

  it('maps 415 to unsupported_media_type', async () => {
    respond = () =>
      Promise.resolve(
        answer(415, errorBody('unsupported_media_type', 'This file type is not supported.')),
      )
    const client = createClient({ fetch: fetchStub })

    const error = (await client
      .upload('/wishes/7/picture', pictureForm())
      .catch((caught: unknown) => caught)) as ApiError

    expect(error.status).toBe(415)
    expect(error.code).toBe(ErrorCode.unsupportedMediaType)
  })

  it('keeps the status of a refusal that is not the error shape', async () => {
    // A gateway answering for the API, with an HTML page for a large upload.
    respond = () =>
      Promise.resolve(
        new Response('<html>Request Entity Too Large</html>', {
          status: 413,
          headers: { 'Content-Type': 'text/html' },
        }),
      )
    const client = createClient({ fetch: fetchStub })

    const error = (await client
      .upload('/wishes/7/picture', pictureForm())
      .catch((caught: unknown) => caught)) as ApiError

    expect(error.status).toBe(413)
    expect(error.code).toBe(ErrorCode.internal)
    expect(error.message).not.toContain('html')
  })

  it('reads the wait of a 429', async () => {
    respond = () =>
      Promise.resolve(
        answer(429, errorBody('too_many_requests', 'Slow down.'), { 'Retry-After': '30' }),
      )
    const client = createClient({ fetch: fetchStub })

    const error = (await client
      .upload('/wishes/7/picture', pictureForm())
      .catch((caught: unknown) => caught)) as ApiError

    expect(error.retryAfter).toBe(30)
  })

  it('calls onUnauthenticated on a 401, once', async () => {
    respond = () =>
      Promise.resolve(answer(401, errorBody('unauthenticated', 'Please sign in again.')))
    const onUnauthenticated = vi.fn()
    const client = createClient({ fetch: fetchStub, onUnauthenticated })

    const error = (await client
      .upload('/wishes/7/picture', pictureForm())
      .catch((caught: unknown) => caught)) as ApiError

    expect(error.isUnauthenticated).toBe(true)
    expect(onUnauthenticated).toHaveBeenCalledTimes(1)
  })

  it('turns a lost connection into a transport error', async () => {
    respond = () => Promise.reject(new TypeError('Failed to fetch'))
    const client = createClient({ fetch: fetchStub })

    const error = (await client
      .upload('/wishes/7/picture', pictureForm())
      .catch((caught: unknown) => caught)) as ApiError

    expect(error.code).toBe(ErrorCode.network)
    expect(error.isTransport).toBe(true)
    expect(error.status).toBe(0)
  })

  it('ends when the caller cancels, and says so', async () => {
    respond = (_url, init) =>
      new Promise((_resolve, reject) => {
        init.signal?.addEventListener('abort', () => {
          reject(new DOMException('aborted', 'AbortError'))
        })
      })
    const controller = new AbortController()
    const client = createClient({ fetch: fetchStub })

    const pending = client.upload('/wishes/7/picture', pictureForm(), {
      signal: controller.signal,
    })
    controller.abort()
    const error = (await pending.catch((caught: unknown) => caught)) as ApiError

    expect(error.code).toBe(ErrorCode.network)
    expect(error.message).toContain('cancelled')
  })

  it('gives an upload two minutes unless the call or the client says otherwise', async () => {
    const timeout = vi.spyOn(AbortSignal, 'timeout')
    const client = createClient({ fetch: fetchStub, timeoutMs: 5_000 })

    await client.upload('/wishes/7/picture', pictureForm())
    await client.upload('/wishes/7/picture', pictureForm(), { timeoutMs: 9_000 })
    await client.post('/wishes', { title: 'lamp' })

    expect(timeout.mock.calls.map(([ms]) => ms)).toEqual([120_000, 9_000, 5_000])
  })

  it('reports a timeout as its own code', async () => {
    respond = (_url, init) =>
      new Promise((_resolve, reject) => {
        init.signal?.addEventListener('abort', () => {
          reject(new DOMException('timed out', 'TimeoutError'))
        })
      })
    const client = createClient({ fetch: fetchStub })

    const error = (await client
      .upload('/wishes/7/picture', pictureForm(), { timeoutMs: 10 })
      .catch((caught: unknown) => caught)) as ApiError

    expect(error.code).toBe(ErrorCode.timeout)
  })

  it('works on the bearer client with the token, no cookie and no CSRF header', async () => {
    const client = createClient({ fetch: fetchStub, auth: { mode: 'bearer' } })

    await client.upload('/wishes/7/picture', pictureForm())

    const headers = calls[0].init.headers as Record<string, string>
    expect(calls[0].init.credentials).toBe('omit')
    expect(headers).not.toHaveProperty('X-CSRF-Token')
    expect(Object.keys(headers).map((name) => name.toLowerCase())).not.toContain('content-type')
  })
})
