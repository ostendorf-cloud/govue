<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { computed, ref } from 'vue'

import type { PasswordChangeResult } from '../api/account'
import type { ApiClient } from '../api/client'
import { useForm } from '../composables/useForm'
import { useGovueText } from '../i18n/plugin'
import { MIN_PASSWORD_LENGTH, passwordTooShort, requiredErrors } from './accountForm'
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
     * request does not set skipUnauthenticatedHook: a 401 is a lost session,
     * and the client's onUnauthenticated hears it. The client needs
     * csrfToken, or the server answers 403.
     */
    client: ApiClient
    /** The password change route, relative to the client's base URL. */
    path?: string
    /** False hides the form, the `password` flag of the info answer. */
    enabled?: boolean
    disabled?: boolean
    headingLevel?: HeadingLevel
  }>(),
  { path: '/account/password', enabled: true, disabled: false, headingLevel: 2 },
)

const emit = defineEmits<{
  /** The password changed. The form starts no session: the server ended every
   *  one, this page's included, so the site sends the person to its login. */
  changed: [result: PasswordChangeResult]
}>()

const { t } = useGovueText()

const result = ref<PasswordChangeResult>()

const form = useForm({
  initial: { current_password: '', new_password: '' },
  validate: (values) => {
    const errors = requiredErrors(values, ['current_password', 'new_password'], t)
    if (!errors.new_password && passwordTooShort(values.new_password)) {
      errors.new_password = t('govue.account.error.passwordTooShort', { min: MIN_PASSWORD_LENGTH })
    }
    return errors
  },
  submit: async (values) => {
    let answer: PasswordChangeResult
    try {
      answer = await props.client.post<PasswordChangeResult>(props.path, { ...values })
    } catch (caught) {
      throw localizeAccountError(caught, t)
    }
    // Neither password has a reason to stay in the page.
    form.values.current_password = ''
    form.values.new_password = ''
    result.value = answer
    emit('changed', answer)
  },
})

const { values, submitting, problem, requestId } = form
const locked = computed(() => props.disabled || submitting.value)
const doneKey = computed(() =>
  result.value?.sessions_ended === false
    ? 'govue.account.password.doneSessionsLeft'
    : 'govue.account.password.done',
)
</script>

<template>
  <GovueCard
    v-if="enabled"
    as="section"
    :title="t('govue.account.password.title')"
    :heading-level="headingLevel"
  >
    <!-- The change ended every session, so the form has nothing left to do. -->
    <p v-if="result" role="status" class="text-base text-text">{{ t(doneKey) }}</p>

    <form
      v-else
      class="flex flex-col gap-4"
      novalidate
      :aria-label="t('govue.account.password.title')"
      :aria-busy="submitting ? 'true' : undefined"
      @submit.prevent="form.handleSubmit()"
    >
      <p class="text-sm text-text-muted">{{ t('govue.account.password.intro') }}</p>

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

      <GovueField
        :label="t('govue.account.field.newPassword')"
        :hint="t('govue.account.field.passwordHint', { min: MIN_PASSWORD_LENGTH })"
        :error="form.errorOf('new_password')"
        required
        :disabled="locked"
      >
        <GovueInput
          v-model="values.new_password"
          type="password"
          autocomplete="new-password"
          @blur="form.blur('new_password')"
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
          {{ t('govue.account.password.submit') }}
        </GovueButton>
      </div>
    </form>
  </GovueCard>
</template>
