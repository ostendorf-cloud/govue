<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { computed, onBeforeUnmount, onMounted, ref } from 'vue'

import type { OidcLinkResult, OidcProvider } from '../api/account'
import type { ApiClient } from '../api/client'
import { useGovueText } from '../i18n/plugin'
import { isBearerClient } from '../composables/usePasskey'
import { type LinkOutcome, localizeAccountError, providerUrl, readLinkOutcome } from './accountPage'
import GovueButton from './GovueButton.vue'
import GovueCard from './GovueCard.vue'
import type { HeadingLevel } from './headingLevel'

const props = withDefaults(
  defineProps<{
    /**
     * The client of createClient. A bearer client gets no control: the link
     * runs through the browser's cookie session, which a device token does
     * not have.
     */
    client: ApiClient
    /** The link route, relative to the client's base URL. */
    path?: string
    /** False hides the section, `oidc.enabled` of the info answer. */
    enabled?: boolean
    /** The account has a link already, `oidc.linked` of the info answer. */
    linked?: boolean
    /**
     * The providers of the site, `oidc.providers` of the info answer. One
     * button each, which posts the name as `provider`. Without a list, or with
     * an empty one, the section has the single button and posts `{}`.
     */
    providers?: OidcProvider[]
    /** Where the browser goes. The default is `location.assign`. A single
     *  page app with its own router passes its own. */
    navigate?: (url: string) => void
    disabled?: boolean
    headingLevel?: HeadingLevel
  }>(),
  {
    path: '/account/oidc/link',
    enabled: true,
    linked: false,
    providers: undefined,
    navigate: undefined,
    disabled: false,
    headingLevel: 2,
  },
)

const { t } = useGovueText()

const visible = computed(() => props.enabled && !isBearerClient(props.client))

// The redirect back from the provider says how the link went. Read on mount,
// so a prerendered page and a hydrated one agree.
const outcome = ref<LinkOutcome>()
const busy = ref(false)
// The provider whose button was pressed, so only that one shows the spinner.
const pressed = ref('')

// A back navigation from the provider may restore this page from the cache
// with the button still busy.
function onPageShow(event: PageTransitionEvent): void {
  if (event.persisted) {
    busy.value = false
  }
}

onMounted(() => {
  outcome.value = readLinkOutcome(window.location.search)
  window.addEventListener('pageshow', onPageShow)
})
onBeforeUnmount(() => window.removeEventListener('pageshow', onPageShow))
const problem = ref('')
const requestId = ref('')

async function link(provider?: string): Promise<void> {
  if (busy.value) {
    return
  }
  busy.value = true
  pressed.value = provider ?? ''
  problem.value = ''
  requestId.value = ''
  outcome.value = undefined
  try {
    const answer = await props.client.post<OidcLinkResult>(props.path, provider ? { provider } : {})
    const target = providerUrl(answer?.redirect)
    if (!target) {
      problem.value = t('govue.account.error.generic')
      busy.value = false
      return
    }
    // The page goes away, so the button stays busy: a second click would
    // start a second link.
    if (props.navigate) {
      props.navigate(target)
    } else {
      window.location.assign(target)
    }
  } catch (caught) {
    const error = localizeAccountError(caught, t)
    problem.value = error.message
    requestId.value = error.requestId
    busy.value = false
  }
}
</script>

<template>
  <GovueCard
    v-if="visible"
    as="section"
    :title="t('govue.account.oidc.title')"
    :heading-level="headingLevel"
  >
    <div class="flex flex-col gap-4">
      <p v-if="outcome === 'done'" role="status" class="text-sm text-text">
        {{ t('govue.account.oidc.done') }}
      </p>
      <p v-else-if="outcome === 'failed'" role="alert" class="text-sm text-danger-text">
        {{ t('govue.account.oidc.failed') }}
      </p>

      <p class="text-base text-text">
        {{ linked ? t('govue.account.oidc.linked') : t('govue.account.oidc.unlinked') }}
      </p>

      <div v-if="problem" role="alert" class="flex flex-col gap-1 text-sm text-danger-text">
        <p>{{ problem }}</p>
        <p v-if="requestId" class="text-text-muted">
          {{ t('govue.error.requestId') }}: <code class="font-mono">{{ requestId }}</code>
        </p>
      </div>

      <!--
        There is no unlink route, so a linked account with the one provider has
        nothing to press. With a list the server accepts any identity that no
        other account holds, so the buttons stay.
      -->
      <div v-if="providers && providers.length > 0" class="flex flex-wrap gap-3">
        <GovueButton
          v-for="provider in providers"
          :key="provider.name"
          variant="primary"
          :disabled="disabled || (busy && pressed !== provider.name)"
          :loading="busy && pressed === provider.name"
          @click="link(provider.name)"
        >
          {{ provider.label }}
        </GovueButton>
      </div>
      <div v-else-if="!linked">
        <GovueButton variant="primary" :disabled="disabled" :loading="busy" @click="link()">
          {{ t('govue.account.oidc.link') }}
        </GovueButton>
      </div>
    </div>
  </GovueCard>
</template>
