<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { computed, ref, warn, watchEffect } from 'vue'

import {
  NO_SECOND_FACTOR,
  postPasswordStep,
  postSecondStep,
  type LoginResult,
  type PasswordStepResult,
  type RecoveryLoginResult,
} from '../api/account'
import type { ApiClient } from '../api/client'
import { ApiError } from '../api/errors'
import { useForm } from '../composables/useForm'
import { isBearerClient } from '../composables/usePasskey'
import { useGovueText } from '../i18n/plugin'
import { localizeError, requiredErrors } from './accountForm'
import GovueButton from './GovueButton.vue'
import GovueField from './GovueField.vue'
import GovueInput from './GovueInput.vue'
import GovuePasskeyButton from './GovuePasskeyButton.vue'

/**
 * The two step login of GovueLoginForm (`steps="two"`): the password, then a
 * second step the server offers. It is internal, the form is the public name.
 */
const props = defineProps<{
  client: ApiClient
  path: string
  passkeyPath?: string
  recovery: boolean
  disabled: boolean
}>()

const emit = defineEmits<{
  success: [result: LoginResult]
}>()

const { t } = useGovueText()

// The pending login lives in a cookie the server sets, which a bearer client
// never sends. The form fails closed, as GovueContactForm does.
const bearer = computed(() => isBearerClient(props.client))
watchEffect(() => {
  if (bearer.value) {
    warn('GovueLoginForm steps="two" refuses a bearer client: the pending login needs a cookie.')
  }
})

type Method = 'totp' | 'recovery'

const stage = ref<'password' | 'second'>('password')
const offer = ref({ totp: false, passkey: false })
const method = ref<Method>('totp')

function restart(): void {
  stage.value = 'password'
  offer.value = { totp: false, passkey: false }
  totpForm.reset()
  recoveryForm.reset()
}

const passwordForm = useForm({
  initial: { login: '', password: '' },
  validate: (values) => requiredErrors(values, ['login', 'password'], t),
  submit: async (values) => {
    let result: PasswordStepResult
    try {
      result = await postPasswordStep(props.client, props.path, { ...values })
    } catch (caught) {
      // The one refusal that tells a right password from a wrong one, by
      // design: the person needs to know the account has no second step.
      if (caught instanceof ApiError && caught.code === NO_SECOND_FACTOR) {
        throw new ApiError({
          code: caught.code,
          status: caught.status,
          requestId: caught.requestId,
          message: t('govue.account.login.noSecondFactor'),
        })
      }
      throw localizeError(caught, t)
    }
    passwordForm.values.password = ''
    if (!result.second_step) {
      // The password alone signed in, which only a site that opts in allows.
      emit('success', { ...result, login: typeof result.login === 'string' ? result.login : '' })
      return
    }
    offer.value = { totp: result.totp === true, passkey: result.passkey === true }
    method.value = offer.value.totp || !props.recovery ? 'totp' : 'recovery'
    stage.value = 'second'
  },
})

/**
 * A second step with a code. A 401 is the one answer for a wrong code, an
 * ended pending login and a replayed cookie, so the text names both.
 */
function codeForm(step: Method) {
  const form = useForm({
    initial: { code: '' },
    validate: (values) => requiredErrors(values, ['code'], t),
    submit: async (values) => {
      let result: LoginResult | RecoveryLoginResult
      try {
        result = await postSecondStep(props.client, props.path, step, values.code)
      } catch (caught) {
        if (caught instanceof ApiError && caught.code === 'invalid_credentials') {
          throw new ApiError({
            code: caught.code,
            status: caught.status,
            requestId: caught.requestId,
            message: t('govue.account.login.secondRefused'),
          })
        }
        throw localizeError(caught, t)
      }
      // A used code has no reason to stay in the page.
      form.values.code = ''
      emit('success', result)
    },
  })
  return form
}

const totpForm = codeForm('totp')
const recoveryForm = codeForm('recovery')

const locked = computed(() => props.disabled || passwordForm.submitting.value)
const totpLocked = computed(() => props.disabled || totpForm.submitting.value)
const recoveryLocked = computed(() => props.disabled || recoveryForm.submitting.value)

const canTotp = computed(() => offer.value.totp)
</script>

<template>
  <div v-if="!bearer">
    <form
      v-if="stage === 'password'"
      class="flex flex-col gap-4"
      novalidate
      :aria-label="t('govue.account.login.title')"
      :aria-busy="passwordForm.submitting.value ? 'true' : undefined"
      @submit.prevent="passwordForm.handleSubmit()"
    >
      <GovueField
        :label="t('govue.account.field.login')"
        :error="passwordForm.errorOf('login')"
        required
        :disabled="locked"
      >
        <GovueInput
          v-model="passwordForm.values.login"
          autocomplete="username"
          @blur="passwordForm.blur('login')"
        />
      </GovueField>

      <GovueField
        :label="t('govue.account.field.password')"
        :error="passwordForm.errorOf('password')"
        required
        :disabled="locked"
      >
        <GovueInput
          v-model="passwordForm.values.password"
          type="password"
          autocomplete="current-password"
          @blur="passwordForm.blur('password')"
        />
      </GovueField>

      <div
        v-if="passwordForm.problem.value"
        role="alert"
        class="flex flex-col gap-1 text-sm text-danger-text"
      >
        <p>{{ passwordForm.problem.value }}</p>
        <p v-if="passwordForm.requestId.value" class="text-text-muted">
          {{ t('govue.error.requestId') }}:
          <code class="font-mono">{{ passwordForm.requestId.value }}</code>
        </p>
      </div>

      <GovueButton
        type="submit"
        variant="primary"
        block
        :disabled="disabled"
        :loading="passwordForm.submitting.value"
      >
        {{ t('govue.account.login.continue') }}
      </GovueButton>
    </form>

    <div v-else class="flex flex-col gap-4">
      <p class="text-base text-text">{{ t('govue.account.login.secondIntro') }}</p>

      <form
        v-if="method === 'totp' && canTotp"
        class="flex flex-col gap-4"
        novalidate
        :aria-label="t('govue.account.login.secondTitle')"
        :aria-busy="totpForm.submitting.value ? 'true' : undefined"
        @submit.prevent="totpForm.handleSubmit()"
      >
        <GovueField
          :label="t('govue.account.field.code')"
          :hint="t('govue.account.field.codeHint')"
          :error="totpForm.errorOf('code')"
          required
          :disabled="totpLocked"
        >
          <GovueInput
            v-model="totpForm.values.code"
            autocomplete="one-time-code"
            inputmode="numeric"
            @blur="totpForm.blur('code')"
          />
        </GovueField>

        <div
          v-if="totpForm.problem.value"
          role="alert"
          class="flex flex-col gap-1 text-sm text-danger-text"
        >
          <p>{{ totpForm.problem.value }}</p>
          <p v-if="totpForm.requestId.value" class="text-text-muted">
            {{ t('govue.error.requestId') }}:
            <code class="font-mono">{{ totpForm.requestId.value }}</code>
          </p>
        </div>

        <GovueButton
          type="submit"
          variant="primary"
          block
          :disabled="disabled"
          :loading="totpForm.submitting.value"
        >
          {{ t('govue.account.login.submit') }}
        </GovueButton>
      </form>

      <form
        v-else-if="method === 'recovery'"
        class="flex flex-col gap-4"
        novalidate
        :aria-label="t('govue.account.login.recoveryTitle')"
        :aria-busy="recoveryForm.submitting.value ? 'true' : undefined"
        @submit.prevent="recoveryForm.handleSubmit()"
      >
        <GovueField
          :label="t('govue.account.field.recoveryCode')"
          :hint="t('govue.account.field.recoveryCodeHint')"
          :error="recoveryForm.errorOf('code')"
          required
          :disabled="recoveryLocked"
        >
          <GovueInput
            v-model="recoveryForm.values.code"
            autocomplete="off"
            autocapitalize="characters"
            spellcheck="false"
            @blur="recoveryForm.blur('code')"
          />
        </GovueField>

        <div
          v-if="recoveryForm.problem.value"
          role="alert"
          class="flex flex-col gap-1 text-sm text-danger-text"
        >
          <p>{{ recoveryForm.problem.value }}</p>
          <p v-if="recoveryForm.requestId.value" class="text-text-muted">
            {{ t('govue.error.requestId') }}:
            <code class="font-mono">{{ recoveryForm.requestId.value }}</code>
          </p>
        </div>

        <GovueButton
          type="submit"
          variant="primary"
          block
          :disabled="disabled"
          :loading="recoveryForm.submitting.value"
        >
          {{ t('govue.account.login.submit') }}
        </GovueButton>
      </form>

      <GovuePasskeyButton
        v-if="offer.passkey"
        :client="client"
        mode="second"
        :path="passkeyPath"
        :disabled="disabled"
        @success="emit('success', $event as LoginResult)"
      />

      <div class="flex flex-wrap gap-2">
        <GovueButton
          v-if="recovery && method !== 'recovery'"
          variant="quiet"
          @click="method = 'recovery'"
        >
          {{ t('govue.account.login.recoveryUse') }}
        </GovueButton>
        <GovueButton
          v-if="canTotp && method === 'recovery'"
          variant="quiet"
          @click="method = 'totp'"
        >
          {{ t('govue.account.login.totpUse') }}
        </GovueButton>
        <GovueButton variant="quiet" @click="restart">
          {{ t('govue.account.login.restart') }}
        </GovueButton>
      </div>
    </div>
  </div>
</template>
