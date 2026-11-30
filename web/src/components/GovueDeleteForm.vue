<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { computed, inject, ref } from 'vue'

import type { DeleteResult } from '../api/account'
import type { ApiClient } from '../api/client'
import { useForm } from '../composables/useForm'
import { languageKey, useGovueText } from '../i18n/plugin'
import { requiredErrors } from './accountForm'
import { formatDue, localizeAccountError } from './accountPage'
import GovueButton from './GovueButton.vue'
import GovueCard from './GovueCard.vue'
import GovueConfirmDialog from './GovueConfirmDialog.vue'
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
    /** The deletion route, relative to the client's base URL. */
    path?: string
    /** False hides the form, the `delete` flag of the info answer. */
    enabled?: boolean
    /** The login, named in the confirmation. Without it the text says "this
     *  account". */
    login?: string
    /**
     * The grace period in days, named in the confirmation. It has to equal the
     * server's `Config.DeleteGrace`, whose default is seven days: the info
     * answer does not carry it.
     */
    graceDays?: number
    disabled?: boolean
    headingLevel?: HeadingLevel
  }>(),
  {
    path: '/account/delete',
    enabled: true,
    login: undefined,
    graceDays: 7,
    disabled: false,
    headingLevel: 2,
  },
)

const emit = defineEmits<{
  /** The server queued the deletion. Every session has ended. */
  queued: [result: DeleteResult]
}>()

const { t } = useGovueText()
const language = inject(languageKey, null)

const asking = ref(false)
const result = ref<DeleteResult>()

const form = useForm({
  initial: { current_password: '' },
  validate: (values) => requiredErrors(values, ['current_password'], t),
  submit: async (values) => {
    let answer: DeleteResult
    try {
      answer = await props.client.post<DeleteResult>(props.path, { ...values })
    } catch (caught) {
      throw localizeAccountError(caught, t)
    } finally {
      asking.value = false
    }
    form.values.current_password = ''
    result.value = answer
    emit('queued', answer)
  },
})

const { values, submitting, problem, requestId } = form
const locked = computed(() => props.disabled || submitting.value)

const period = computed(() =>
  props.graceDays === 1
    ? t('govue.account.delete.period.one')
    : t('govue.account.delete.period.many', { n: props.graceDays }),
)

const due = computed(() =>
  result.value ? formatDue(result.value.due, language?.locale.value ?? 'en') : undefined,
)

/** The password is checked first, so the question is never asked for nothing.
 *  The dialog's confirm is what sends the request. */
function ask(): void {
  form.blur('current_password')
  if (!form.errors.value.current_password) {
    asking.value = true
  }
}
</script>

<template>
  <GovueCard
    v-if="enabled"
    as="section"
    :title="t('govue.account.delete.title')"
    :heading-level="headingLevel"
  >
    <p v-if="result" role="status" class="text-base text-text">
      {{ due ? t('govue.account.delete.queued', { due }) : t('govue.account.delete.queuedNoDate') }}
    </p>

    <form
      v-else
      class="flex flex-col gap-4"
      novalidate
      :aria-label="t('govue.account.delete.title')"
      :aria-busy="submitting ? 'true' : undefined"
      @submit.prevent="ask"
    >
      <p class="text-sm text-text-muted">{{ t('govue.account.delete.intro') }}</p>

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
        <GovueButton type="submit" variant="danger" :disabled="disabled" :loading="submitting">
          {{ t('govue.account.delete.submit') }}
        </GovueButton>
      </div>
    </form>

    <GovueConfirmDialog
      v-model:open="asking"
      :title="t('govue.account.delete.dialogTitle')"
      :message="t('govue.account.delete.dialogMessage', { period })"
      :subject="login ?? t('govue.account.delete.subject')"
      :confirm-label="t('govue.account.delete.confirm')"
      :loading="submitting"
      @confirm="form.handleSubmit()"
    />
  </GovueCard>
</template>
