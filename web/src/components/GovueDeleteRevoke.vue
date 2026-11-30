<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import type { RevokeResult } from '../api/account'
import type { ApiClient } from '../api/client'
import { useLinkToken } from '../composables/useLinkToken'
import { useGovueText } from '../i18n/plugin'
import GovueButton from './GovueButton.vue'
import GovueCard from './GovueCard.vue'
import type { HeadingLevel } from './headingLevel'

const props = withDefaults(
  defineProps<{
    /**
     * The client of createClient. The page needs no session, and login is
     * blocked while a deletion is queued. Its request sets
     * skipUnauthenticatedHook.
     */
    client: ApiClient
    /** The revoke route, relative to the client's base URL. */
    path?: string
    /** The query parameter of the link that holds the token. */
    tokenParam?: string
    /** False hides the page, for a site that left the deletion off. */
    enabled?: boolean
    headingLevel?: HeadingLevel
  }>(),
  { path: '/account/delete/revoke', tokenParam: 'token', enabled: true, headingLevel: 2 },
)

const emit = defineEmits<{
  /** The deletion is cancelled. Every session ended, and none starts. */
  revoked: [result: RevokeResult]
}>()

const { t } = useGovueText()

const link = useLinkToken<RevokeResult>({
  client: () => props.client,
  path: () => props.path,
  param: () => props.tokenParam,
  t,
})
const { ready, hasToken, busy, result, problem, requestId } = link

async function revoke(): Promise<void> {
  const answer = await link.run()
  if (answer !== undefined) {
    emit('revoked', answer)
  }
}
</script>

<template>
  <GovueCard
    v-if="enabled"
    as="section"
    :title="t('govue.account.deleteRevoke.title')"
    :heading-level="headingLevel"
  >
    <div class="flex flex-col gap-4">
      <template v-if="result">
        <p role="status" class="text-base text-text">
          {{ t('govue.account.deleteRevoke.done') }}
        </p>
        <!-- The revocation stands and cannot be retried. The person is told
             what is left. -->
        <p v-if="result.sessions_ended === false" class="text-sm text-text">
          {{ t('govue.account.deleteRevoke.sessionsLeft') }}
        </p>
      </template>

      <template v-else>
        <p class="text-sm text-text-muted">{{ t('govue.account.deleteRevoke.intro') }}</p>

        <p v-if="ready && !hasToken && !problem" role="alert" class="text-sm text-danger-text">
          {{ t('govue.account.link.missing') }}
        </p>

        <div v-if="problem" role="alert" class="flex flex-col gap-1 text-sm text-danger-text">
          <p>{{ problem }}</p>
          <p v-if="requestId" class="text-text-muted">
            {{ t('govue.error.requestId') }}: <code class="font-mono">{{ requestId }}</code>
          </p>
        </div>

        <div>
          <GovueButton
            variant="primary"
            :disabled="!ready || !hasToken"
            :loading="busy"
            @click="revoke"
          >
            {{ t('govue.account.deleteRevoke.button') }}
          </GovueButton>
        </div>
      </template>
    </div>
  </GovueCard>
</template>
