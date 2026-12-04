<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'

import type { OidcIdentity, OidcLinkResult, OidcProvider } from '../api/account'
import type { ApiClient } from '../api/client'
import { ApiError, ErrorCode } from '../api/errors'
import { useForm } from '../composables/useForm'
import { useGovueText } from '../i18n/plugin'
import { isBearerClient } from '../composables/usePasskey'
import { requiredErrors } from './accountForm'
import {
  type LinkOutcome,
  localizeAccountError,
  localizeUnlinkError,
  providerUrl,
  readLinkOutcome,
} from './accountPage'
import GovueButton from './GovueButton.vue'
import GovueCard from './GovueCard.vue'
import GovueConfirmDialog from './GovueConfirmDialog.vue'
import GovueField from './GovueField.vue'
import GovueInput from './GovueInput.vue'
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
    /**
     * The linked identities, `oidc.identities` of the info answer. The list
     * names each one by its provider and shows nothing else of it.
     */
    identities?: OidcIdentity[]
    /** The site offers the unlink, `oidc.unlink` of the info answer. */
    unlink?: boolean
    /**
     * The account has a password, `has_password` of the info answer. The
     * unlink asks for it, so an account without one sees a text instead of
     * the buttons. The default is false: the safe reading of a missing flag.
     */
    hasPassword?: boolean
    /** The unlink route, relative to the client's base URL. */
    unlinkPath?: string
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
    identities: undefined,
    unlink: false,
    hasPassword: false,
    unlinkPath: '/account/oidc/unlink',
    navigate: undefined,
    disabled: false,
    headingLevel: 2,
  },
)

const emit = defineEmits<{
  /** The server removed a link, or said it was gone already. The info answer
   *  is stale: a page may ask for it again. */
  unlinked: []
}>()

const { t } = useGovueText()

// The list is the prop's, minus what this section unlinked since. A new answer
// of the page replaces it.
const items = ref<OidcIdentity[]>([...(props.identities ?? [])])
watch(
  () => props.identities,
  (next) => {
    items.value = [...(next ?? [])]
  },
)

// With the unlink on, the list is the truth: removing the last link has to
// show "not linked" without a new info answer.
const isLinked = computed(() => (props.unlink ? items.value.length > 0 : props.linked))

/** The name of an identity: its provider's label, never anything of the
 *  identity itself. Two of one provider get a number, so a person can tell
 *  the buttons apart. */
function nameOf(item: OidcIdentity): string {
  const base = item.label || item.provider || t('govue.account.oidc.identityFallback')
  const same = items.value.filter(
    (o) => (o.label || o.provider || '') === (item.label || item.provider || ''),
  )
  return same.length > 1 ? `${base} (${same.indexOf(item) + 1})` : base
}

const canUnlink = computed(() => props.unlink && props.hasPassword && items.value.length > 0)
const needsPassword = computed(() => props.unlink && !props.hasPassword && items.value.length > 0)

const asking = ref(false)
const target = ref<OidcIdentity>()
const unlinkedDone = ref(false)

const form = useForm({
  initial: { current_password: '' },
  validate: (values) => requiredErrors(values, ['current_password'], t),
  submit: async (values) => {
    const picked = target.value
    if (!picked) {
      return
    }
    try {
      await props.client.post(props.unlinkPath, {
        id: picked.id,
        current_password: values.current_password,
      })
    } catch (caught) {
      // A link that is gone is gone: the list drops it and the person is told.
      if (caught instanceof ApiError && caught.code === ErrorCode.notFound) {
        items.value = items.value.filter((o) => o.id !== picked.id)
        emit('unlinked')
      }
      throw localizeUnlinkError(caught, t)
    } finally {
      asking.value = false
    }
    items.value = items.value.filter((o) => o.id !== picked.id)
    form.values.current_password = ''
    unlinkedDone.value = true
    emit('unlinked')
  },
})

const { values, submitting, problem: unlinkProblem, requestId: unlinkRequestId } = form

/** The password is checked first, so the question is never asked for nothing.
 *  The dialog's confirm is what sends the request. */
function ask(item: OidcIdentity): void {
  unlinkedDone.value = false
  form.blur('current_password')
  if (!form.errors.value.current_password) {
    target.value = item
    asking.value = true
  }
}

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

      <p v-if="unlinkedDone" role="status" class="text-sm text-text">
        {{ t('govue.account.oidc.unlinkDone') }}
      </p>

      <p class="text-base text-text">
        {{ isLinked ? t('govue.account.oidc.linked') : t('govue.account.oidc.unlinked') }}
      </p>

      <ul
        v-if="items.length > 0"
        class="flex flex-col gap-2"
        :aria-label="t('govue.account.oidc.listLabel')"
      >
        <li
          v-for="item in items"
          :key="item.id"
          class="flex flex-wrap items-center justify-between gap-3 rounded-md bg-bg-subtle px-3 py-2"
        >
          <span class="text-base font-semibold text-text">{{ nameOf(item) }}</span>
          <GovueButton
            v-if="canUnlink"
            variant="secondary"
            :disabled="disabled || submitting"
            :aria-label="t('govue.account.oidc.unlinkNamed', { name: nameOf(item) })"
            @click="ask(item)"
          >
            {{ t('govue.account.oidc.unlink') }}
          </GovueButton>
        </li>
      </ul>

      <p v-if="needsPassword" class="text-sm text-text-muted">
        {{ t('govue.account.oidc.unlinkNeedsPassword') }}
      </p>

      <GovueField
        v-if="canUnlink"
        :label="t('govue.account.field.currentPassword')"
        :hint="t('govue.account.oidc.unlinkHint')"
        :error="form.errorOf('current_password')"
        required
        :disabled="disabled || submitting"
      >
        <GovueInput
          v-model="values.current_password"
          type="password"
          autocomplete="current-password"
          @blur="form.blur('current_password')"
        />
      </GovueField>

      <div v-if="unlinkProblem" role="alert" class="flex flex-col gap-1 text-sm text-danger-text">
        <p>{{ unlinkProblem }}</p>
        <p v-if="unlinkRequestId" class="text-text-muted">
          {{ t('govue.error.requestId') }}: <code class="font-mono">{{ unlinkRequestId }}</code>
        </p>
      </div>

      <div v-if="problem" role="alert" class="flex flex-col gap-1 text-sm text-danger-text">
        <p>{{ problem }}</p>
        <p v-if="requestId" class="text-text-muted">
          {{ t('govue.error.requestId') }}: <code class="font-mono">{{ requestId }}</code>
        </p>
      </div>

      <!-- With a list the server accepts any identity that no other account
           holds, so the link buttons stay for a linked account. -->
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
      <div v-else-if="!isLinked">
        <GovueButton variant="primary" :disabled="disabled" :loading="busy" @click="link()">
          {{ t('govue.account.oidc.link') }}
        </GovueButton>
      </div>
    </div>

    <GovueConfirmDialog
      v-model:open="asking"
      :title="t('govue.account.oidc.dialogTitle')"
      :message="t('govue.account.oidc.dialogMessage')"
      :subject="target ? nameOf(target) : ''"
      :confirm-label="t('govue.account.oidc.unlinkConfirm')"
      :loading="submitting"
      @confirm="form.handleSubmit()"
    />
  </GovueCard>
</template>
