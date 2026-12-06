<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { computed, onBeforeUnmount, ref, warn, watchEffect } from 'vue'

import { postRecoveryCodes } from '../api/account'
import type { ApiClient } from '../api/client'
import { ApiError } from '../api/errors'
import { useForm } from '../composables/useForm'
import { isBearerClient } from '../composables/usePasskey'
import { useGovueText } from '../i18n/plugin'
import { requiredErrors } from './accountForm'
import { localizeAccountError } from './accountPage'
import GovueButton from './GovueButton.vue'
import GovueCard from './GovueCard.vue'
import GovueField from './GovueField.vue'
import GovueInput from './GovueInput.vue'
import type { HeadingLevel } from './headingLevel'

const props = withDefaults(
  defineProps<{
    /**
     * The client of createClient. The form is for a signed in account, so its
     * request does not set skipUnauthenticatedHook. The client needs
     * csrfToken, or the server answers 403. A bearer client gets no form.
     */
    client: ApiClient
    /** The route of the new set, relative to the client's base URL. */
    path?: string
    /**
     * How many codes the account holds, when the site knows: the
     * `recovery_codes_left` of a recovery code login. Shown as a note.
     */
    left?: number
    disabled?: boolean
    headingLevel?: HeadingLevel
  }>(),
  {
    path: '/account/recovery-codes',
    left: undefined,
    disabled: false,
    headingLevel: 2,
  },
)

const emit = defineEmits<{
  /** A new set was made and is on screen. The codes are not part of the event. */
  generated: []
  /** The person confirmed the save and the codes left the page. */
  done: []
}>()

const { t } = useGovueText()

const bearer = computed(() => isBearerClient(props.client))
watchEffect(() => {
  if (bearer.value) {
    warn('GovueRecoveryCodes refuses a bearer client: recovery needs the cookie client.')
  }
})

// The set is shown once and kept nowhere else: not in storage, not in an
// event, not in a prop. Hiding it, or leaving the page, drops it.
const codes = ref<string[]>([])
const finished = ref(false)

function hide(): void {
  codes.value = []
}
onBeforeUnmount(hide)

const form = useForm({
  // The field is named as the account page forms name it, which is where
  // localizeAccountError puts a wrong password. The request body says `password`.
  initial: { current_password: '' },
  validate: (values) => requiredErrors(values, ['current_password'], t),
  submit: async (values) => {
    let set: string[]
    try {
      set = (await postRecoveryCodes(props.client, props.path, values.current_password)).codes
    } catch (caught) {
      if (caught instanceof ApiError && caught.status === 404) {
        throw new ApiError({
          code: caught.code,
          status: caught.status,
          requestId: caught.requestId,
          message: t('govue.account.recovery.unavailable'),
        })
      }
      throw localizeAccountError(caught, t)
    }
    // The password has no reason to stay in the page.
    form.values.current_password = ''
    if (!Array.isArray(set) || set.length === 0) {
      throw new ApiError({ code: 'internal', message: t('govue.account.error.generic') })
    }
    codes.value = set
    finished.value = false
    emit('generated')
  },
})

const { values, submitting, problem, requestId } = form
const locked = computed(() => props.disabled || submitting.value)

function confirmSaved(): void {
  hide()
  finished.value = true
  emit('done')
}

/**
 * The code in four groups joined by '-', as the server writes it. Dashes and
 * spaces are stripped first, so the shown form is one whatever the server sends.
 */
function grouped(code: string): string {
  return (code.replace(/[-\s]/g, '').match(/.{1,4}/g) ?? []).join('-')
}
</script>

<template>
  <GovueCard
    v-if="!bearer"
    as="section"
    :title="t('govue.account.recovery.title')"
    :heading-level="headingLevel"
  >
    <div v-if="codes.length > 0" class="flex flex-col gap-4">
      <p role="status" class="text-base text-text">{{ t('govue.account.recovery.shownIntro') }}</p>

      <ol
        :aria-label="t('govue.account.recovery.listLabel')"
        class="grid list-none grid-cols-1 gap-2 p-0 sm:grid-cols-2"
      >
        <li v-for="code in codes" :key="code">
          <code class="font-mono text-base text-text">{{ grouped(code) }}</code>
        </li>
      </ol>

      <div>
        <GovueButton variant="primary" @click="confirmSaved">
          {{ t('govue.account.recovery.saved') }}
        </GovueButton>
      </div>
    </div>

    <form
      v-else
      class="flex flex-col gap-4"
      novalidate
      :aria-label="t('govue.account.recovery.title')"
      :aria-busy="submitting ? 'true' : undefined"
      @submit.prevent="form.handleSubmit()"
    >
      <p class="text-sm text-text-muted">{{ t('govue.account.recovery.intro') }}</p>
      <p v-if="left !== undefined && left >= 0" class="text-sm text-text-muted">
        {{ t('govue.account.recovery.left', { n: left }) }}
      </p>
      <p v-if="finished" role="status" class="text-base text-text">
        {{ t('govue.account.recovery.hidden') }}
      </p>

      <GovueField
        :label="t('govue.account.field.currentPassword')"
        :error="form.errorOf('current_password')"
        required
        :disabled="locked"
      >
        <GovueInput
          v-model="values.current_password"
          type="password"
          autocomplete="current-password"
          @blur="form.blur('current_password')"
        />
      </GovueField>

      <div v-if="problem" role="alert" class="flex flex-col gap-1 text-sm text-danger-text">
        <p>{{ problem }}</p>
        <p v-if="requestId" class="text-text-muted">
          {{ t('govue.error.requestId') }}: <code class="font-mono">{{ requestId }}</code>
        </p>
      </div>

      <div>
        <GovueButton type="submit" variant="primary" :disabled="disabled" :loading="submitting">
          {{ t('govue.account.recovery.submit') }}
        </GovueButton>
      </div>
    </form>
  </GovueCard>
</template>
