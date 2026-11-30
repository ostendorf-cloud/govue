<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { computed, ref } from 'vue'

import type { ApiClient } from '../api/client'
import { useForm } from '../composables/useForm'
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
     * request does not set skipUnauthenticatedHook: a 401 is a lost session.
     */
    client: ApiClient
    /** The mail change route, relative to the client's base URL. */
    path?: string
    /** False hides the form, the `email` flag of the info answer. */
    enabled?: boolean
    disabled?: boolean
    headingLevel?: HeadingLevel
  }>(),
  { path: '/account/email', enabled: true, disabled: false, headingLevel: 2 },
)

const emit = defineEmits<{
  /** The server took the request, with its one 202 for every address. The
   *  login does not change before the new address confirmed it. */
  requested: []
}>()

const { t } = useGovueText()

const sent = ref(false)

const form = useForm({
  initial: { current_password: '', new_email: '' },
  validate: (values) => requiredErrors(values, ['current_password', 'new_email'], t),
  submit: async (values) => {
    sent.value = false
    try {
      await props.client.post(props.path, { ...values })
    } catch (caught) {
      throw localizeAccountError(caught, t)
    }
    form.values.current_password = ''
    form.values.new_email = ''
    sent.value = true
    emit('requested')
  },
})

const { values, submitting, problem, requestId } = form
const locked = computed(() => props.disabled || submitting.value)
</script>

<template>
  <GovueCard
    v-if="enabled"
    as="section"
    :title="t('govue.account.email.title')"
    :heading-level="headingLevel"
  >
    <form
      class="flex flex-col gap-4"
      novalidate
      :aria-label="t('govue.account.email.title')"
      :aria-busy="submitting ? 'true' : undefined"
      @submit.prevent="form.handleSubmit()"
    >
      <p class="text-sm text-text-muted">{{ t('govue.account.email.intro') }}</p>

      <GovueField
        :label="t('govue.account.field.newEmail')"
        :error="form.errorOf('new_email')"
        required
        :disabled="locked"
      >
        <GovueInput
          v-model="values.new_email"
          type="email"
          autocomplete="email"
          @blur="form.blur('new_email')"
        />
      </GovueField>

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

      <p v-if="sent" role="status" class="text-sm text-text">
        {{ t('govue.account.email.sent') }}
      </p>

      <div v-if="problem" role="alert" class="flex flex-col gap-1 text-sm text-danger-text">
        <p>{{ problem }}</p>
        <p v-if="requestId" class="text-text-muted">
          {{ t('govue.error.requestId') }}: <code class="font-mono">{{ requestId }}</code>
        </p>
      </div>

      <div>
        <GovueButton type="submit" variant="primary" :disabled="disabled" :loading="submitting">
          {{ t('govue.account.email.submit') }}
        </GovueButton>
      </div>
    </form>
  </GovueCard>
</template>
