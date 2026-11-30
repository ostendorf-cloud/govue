<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import type { ApiClient } from '../api/client'
import { useLinkToken } from '../composables/useLinkToken'
import { useGovueText } from '../i18n/plugin'
import GovueButton from './GovueButton.vue'
import GovueCard from './GovueCard.vue'
import type { HeadingLevel } from './headingLevel'

const props = withDefaults(
  defineProps<{
    /**
     * The client of createClient. The page needs no session, and its request
     * sets skipUnauthenticatedHook.
     */
    client: ApiClient
    /** The confirm route, relative to the client's base URL. */
    path?: string
    /** The query parameter of the link that holds the token. */
    tokenParam?: string
    /** False hides the page, for a site that left the mail change off. */
    enabled?: boolean
    headingLevel?: HeadingLevel
  }>(),
  { path: '/account/email/confirm', tokenParam: 'token', enabled: true, headingLevel: 2 },
)

const emit = defineEmits<{
  /** The new address is the login. The page starts no session. */
  confirmed: []
}>()

const { t } = useGovueText()

const link = useLinkToken<Record<string, unknown>>({
  client: () => props.client,
  path: () => props.path,
  param: () => props.tokenParam,
  // The mail confirm takes the token out of the store before it changes the
  // address, and a 5xx does not put it back.
  serverTakesToken: true,
  t,
})
const { ready, hasToken, busy, result, problem, requestId } = link

async function confirm(): Promise<void> {
  if ((await link.run()) !== undefined) {
    emit('confirmed')
  }
}
</script>

<template>
  <GovueCard
    v-if="enabled"
    as="section"
    :title="t('govue.account.emailConfirm.title')"
    :heading-level="headingLevel"
  >
    <div class="flex flex-col gap-4">
      <p v-if="result" role="status" class="text-base text-text">
        {{ t('govue.account.emailConfirm.done') }}
      </p>

      <template v-else>
        <p class="text-sm text-text-muted">{{ t('govue.account.emailConfirm.intro') }}</p>

        <p v-if="ready && !hasToken && !problem" role="alert" class="text-sm text-danger-text">
          {{ t('govue.account.link.missing') }}
        </p>

        <div v-if="problem" role="alert" class="flex flex-col gap-1 text-sm text-danger-text">
          <p>{{ problem }}</p>
          <p v-if="requestId" class="text-text-muted">
            {{ t('govue.error.requestId') }}: <code class="font-mono">{{ requestId }}</code>
          </p>
        </div>

        <!-- Disabled until the page has read its address, and the one way the
             request leaves: a mail scanner that runs the script does not
             click. -->
        <div>
          <GovueButton
            variant="primary"
            :disabled="!ready || !hasToken"
            :loading="busy"
            @click="confirm"
          >
            {{ t('govue.account.emailConfirm.button') }}
          </GovueButton>
        </div>
      </template>
    </div>
  </GovueCard>
</template>
