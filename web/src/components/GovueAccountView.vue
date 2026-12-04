<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { computed, onMounted, ref } from 'vue'

import type { AccountInfo, DeleteResult, PasswordChangeResult } from '../api/account'
import type { ApiClient } from '../api/client'
import { useGovueText } from '../i18n/plugin'
import { localizeAccountError } from './accountPage'
import GovueCard from './GovueCard.vue'
import GovueDeleteForm from './GovueDeleteForm.vue'
import GovueEmailForm from './GovueEmailForm.vue'
import GovueErrorState from './GovueErrorState.vue'
import GovueOidcLink from './GovueOidcLink.vue'
import GovuePasswordForm from './GovuePasswordForm.vue'
import GovueSkeleton from './GovueSkeleton.vue'
import type { HeadingLevel } from './headingLevel'

const props = withDefaults(
  defineProps<{
    /**
     * The client of createClient. The view is for a signed in account, and a
     * 401 reaches the client's onUnauthenticated hook. The client needs
     * csrfToken for the forms below.
     */
    client: ApiClient
    /** The info route, relative to the client's base URL. */
    infoPath?: string
    /** The routes of the sections, relative to the client's base URL. */
    passwordPath?: string
    emailPath?: string
    oidcPath?: string
    oidcUnlinkPath?: string
    deletePath?: string
    /** The grace period named in the deletion question, in days. It has to
     *  equal the server's `Config.DeleteGrace`. */
    graceDays?: number
    /** Where the browser goes to link the provider, see GovueOidcLink. */
    navigate?: (url: string) => void
    /** The heading level of every section. Level 1 is the page's own. */
    headingLevel?: HeadingLevel
  }>(),
  {
    infoPath: '/account/info',
    passwordPath: undefined,
    emailPath: undefined,
    oidcPath: undefined,
    oidcUnlinkPath: undefined,
    deletePath: undefined,
    graceDays: undefined,
    navigate: undefined,
    headingLevel: 2,
  },
)

const emit = defineEmits<{
  /** The info answer arrived. */
  loaded: [info: AccountInfo]
  /** The password changed. Every session ended: send the person to the login. */
  passwordChanged: [result: PasswordChangeResult]
  /** The deletion is queued. Every session ended. */
  deletionQueued: [result: DeleteResult]
}>()

const { t } = useGovueText()

const info = ref<AccountInfo>()
const loading = ref(true)
const failure = ref<{ message: string; requestId: string }>()

async function load(): Promise<void> {
  loading.value = true
  failure.value = undefined
  try {
    info.value = await props.client.get<AccountInfo>(props.infoPath)
    emit('loaded', info.value)
  } catch (caught) {
    const error = localizeAccountError(caught, t)
    failure.value = { message: error.message, requestId: error.requestId }
  } finally {
    loading.value = false
  }
}

/** Asks for the info again without the skeleton, after a change the section
 *  made itself. A failure keeps what the page shows: the section is right
 *  already, and the next load says the rest. */
async function refresh(): Promise<void> {
  try {
    info.value = await props.client.get<AccountInfo>(props.infoPath)
  } catch {
    // Nothing to add: the section has the answer of its own request.
  }
}

// On mount, not in setup: the prerender has no client to ask, and the page
// shows the skeleton until the browser has the answer.
onMounted(load)

// A control that needs a password is off for an account without one, whatever
// its flag says: the server refuses it anyway.
const withPassword = computed(() => info.value?.has_password === true)
const showNoPassword = computed(
  () =>
    info.value !== undefined &&
    !withPassword.value &&
    (info.value.password || info.value.email || info.value.delete),
)

/** A path prop that is not set leaves the section's own default. */
function paths(value: string | undefined): { path?: string } {
  return value === undefined ? {} : { path: value }
}
</script>

<template>
  <div class="flex flex-col gap-6" :aria-busy="loading ? 'true' : undefined">
    <div v-if="loading" role="status">
      <span class="sr-only">{{ t('govue.account.page.loading') }}</span>
      <GovueCard>
        <GovueSkeleton :lines="4" />
      </GovueCard>
    </div>

    <GovueErrorState
      v-else-if="failure"
      :message="failure.message"
      :request-id="failure.requestId || undefined"
      :heading-level="headingLevel"
      @retry="load"
    />

    <template v-else-if="info">
      <p
        v-if="showNoPassword"
        class="rounded-lg border border-border bg-bg-subtle px-5 py-4 text-base text-text"
      >
        {{
          t(
            info?.oidc?.enabled === true
              ? 'govue.account.page.noPassword'
              : 'govue.account.page.noPasswordNeutral',
          )
        }}
      </p>

      <GovuePasswordForm
        v-bind="paths(passwordPath)"
        :client="client"
        :enabled="info.password === true && withPassword"
        :heading-level="headingLevel"
        @changed="emit('passwordChanged', $event)"
      />

      <!-- Passkeys and the authenticator app are the site's own sections for
           now: it fills this slot with GovuePasskeyButton and its TOTP page. -->
      <slot name="security" :info="info" />

      <GovueEmailForm
        v-bind="paths(emailPath)"
        :client="client"
        :enabled="info.email === true && withPassword"
        :heading-level="headingLevel"
      />

      <GovueOidcLink
        v-bind="paths(oidcPath)"
        :client="client"
        :enabled="info.oidc?.enabled === true"
        :linked="info.oidc?.linked === true"
        :providers="info.oidc?.providers"
        :identities="info.oidc?.identities"
        :unlink="info.oidc?.unlink === true"
        :has-password="withPassword"
        :unlink-path="oidcUnlinkPath"
        :navigate="navigate"
        :heading-level="headingLevel"
        @unlinked="refresh"
      />

      <GovueDeleteForm
        v-bind="paths(deletePath)"
        :client="client"
        :enabled="info.delete === true && withPassword"
        :login="info.login"
        :grace-days="graceDays"
        :heading-level="headingLevel"
        @queued="emit('deletionQueued', $event)"
      />
    </template>
  </div>
</template>
