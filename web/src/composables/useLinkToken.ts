// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { onMounted, ref, type Ref } from 'vue'

import type { ApiClient } from '../api/client'
import { ApiError } from '../api/errors'
import type { LanguageState } from '../i18n/plugin'
import { localizeAccountError, takeLinkToken } from '../components/accountPage'

export interface LinkTokenOptions {
  client: () => ApiClient
  path: () => string
  /** The name of the query parameter that holds the token. */
  param: () => string
  /**
   * True when the server deletes the token before it acts, so that a 5xx
   * leaves no token to retry with. The token is then dropped and the text asks
   * for a new link. False, the default, keeps the token for a retry.
   */
  serverTakesToken?: boolean
  t: LanguageState['t']
}

export interface LinkToken<R> {
  /** The page has mounted, so the address was read. Before that nothing is
   *  known, and a prerendered page shows a button that waits. */
  ready: Readonly<Ref<boolean>>
  /** The address held a token. The token itself is never exposed. */
  hasToken: Readonly<Ref<boolean>>
  busy: Readonly<Ref<boolean>>
  /** The answer of the one successful request. */
  result: Readonly<Ref<R | undefined>>
  problem: Readonly<Ref<string>>
  requestId: Readonly<Ref<string>>
  /** Posts the token. It is called from a click and from nowhere else. */
  run: () => Promise<R | undefined>
}

/**
 * useLinkToken is the shape of the two pages a mail link opens without a
 * session: read the token from the address once, take it out of the address
 * bar, keep it in a variable of this closure, and post it after a click.
 *
 * The token lives in a plain variable. It is in no ref, no storage, no
 * rendered text and no error, so nothing a template or a devtools panel shows
 * holds it. A failed request keeps it for a retry with the same button. A
 * token the server calls invalid is dropped, since the same one fails again.
 * So is the token of a route that takes it before it acts, after a 5xx.
 */
export function useLinkToken<R extends object>(options: LinkTokenOptions): LinkToken<R> {
  const ready = ref(false)
  const hasToken = ref(false)
  const busy = ref(false)
  const result = ref<R>()
  const problem = ref('')
  const requestId = ref('')

  let token: string | undefined

  onMounted(() => {
    token = takeLinkToken(options.param())
    hasToken.value = token !== undefined
    ready.value = true
  })

  async function run(): Promise<R | undefined> {
    if (busy.value || token === undefined) {
      return undefined
    }
    busy.value = true
    problem.value = ''
    requestId.value = ''
    try {
      // No session is involved, so a 401 never means a lost one.
      const answer = await options
        .client()
        .post<R>(options.path(), { token }, { skipUnauthenticatedHook: true })
      token = undefined
      hasToken.value = false
      result.value = answer ?? ({} as R)
      return result.value
    } catch (caught) {
      const error = localizeAccountError(caught, options.t)
      problem.value = error.message
      requestId.value = error.requestId
      if (caught instanceof ApiError && caught.code === 'token_invalid') {
        token = undefined
        hasToken.value = false
      } else if (options.serverTakesToken && caught instanceof ApiError && caught.status >= 500) {
        // The server took the token before it failed and a 5xx does not give
        // it back, so a retry would only end in token_invalid.
        token = undefined
        hasToken.value = false
        problem.value = options.t('govue.account.error.linkUsedUp')
      }
      return undefined
    } finally {
      busy.value = false
    }
  }

  return { ready, hasToken, busy, result, problem, requestId, run }
}
