<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

// The MCP section of an account settings page: the endpoint, the tools and the
// scopes, the tokens of one owner with a mint and a revoke, and the client
// blocks. It takes no client and makes no request. The app owns every call and
// every error, and reports them through `busy`, `problem` and `secret`.
// docs/concepts/mcp-access.md is the spec.
import { computed, inject, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'

import { languageKey, useGovueText } from '../i18n/plugin'
import GovueBadge, { type BadgeKind } from './GovueBadge.vue'
import GovueButton from './GovueButton.vue'
import GovueCard from './GovueCard.vue'
import GovueConfirmDialog from './GovueConfirmDialog.vue'
import GovueField from './GovueField.vue'
import GovueInput from './GovueInput.vue'
import GovueSelect from './GovueSelect.vue'
import { type HeadingLevel, headingTag } from './headingLevel'
import {
  formatDay,
  middleLifetime,
  tokenStatus,
  type McpBusy,
  type McpMint,
  type McpProblem,
  type McpScope,
  type McpToken,
  type McpTokenStatus,
  type McpTool,
} from './mcpAccess'
import { MCP_TOKEN_VARIABLE, mcpClientBlocks, renderMcpClientBlock } from './mcpClientBlocks'

const props = withDefaults(
  defineProps<{
    /** The absolute URL of the MCP endpoint, built by the app from its public
     *  origin. The client blocks hold it unchanged. */
    endpoint: string
    /** The tools of the server, in the page language. */
    tools: readonly McpTool[]
    /** The scopes of the app, in the page language. */
    scopes: readonly McpScope[]
    /** The tokens of the owner. This is the token status. */
    tokens: readonly McpToken[]
    /** The limit of tokens an owner holds, named in the limit texts. Every app passes
     *  10. The component never counts against it: the server decides, see
     *  `limitReached` and `problem`. */
    maxTokens: number
    /** The lifetimes in days the app allows. The form starts on the middle one. */
    lifetimes: readonly number[]
    /**
     * The one time secret, set by the app after a mint and empty otherwise.
     * It is shown once, in memory only: the component never stores it, never
     * copies it into a state of its own and leaves nothing behind when it
     * is hidden. The app drops it on `secret-hidden`.
     */
    secret?: string
    headingLevel?: HeadingLevel
    /** The call of the app that is running. */
    busy?: McpBusy
    /** The error of the app, mapped to one of three. `tokenLimit` is the 409
     *  `token_limit` of a mint. */
    problem?: McpProblem
    /**
     * The owner holds as many tokens as the server counts against the limit, so
     * the text replaces the form. The app sets it from its own count, which
     * holds every token that is not revoked, an expired one included. The
     * component makes no count of its own.
     */
    limitReached?: boolean
  }>(),
  { secret: '', headingLevel: 2, busy: undefined, problem: undefined, limitReached: false },
)

defineSlots<{
  /**
   * The reason of a refused mint, for the problem `tokenLimit`. It replaces the
   * default text, for an app that words the reason itself.
   */
  'token-limit'?: (props: { maxTokens: number }) => unknown
}>()

const emit = defineEmits<{
  /** The form was filled in and sent. The app mints the token. */
  mint: [request: McpMint]
  /** The question was confirmed. The app revokes the token with this id. */
  revoke: [id: string]
  /** The secret is hidden. The app drops it from its memory. */
  'secret-hidden': []
}>()

const { t } = useGovueText()
const language = inject(languageKey, null)
const locale = computed(() => language?.locale.value ?? 'en')

const subTag = computed(() => headingTag(Math.min(props.headingLevel + 1, 6)))

// --- Copy -----------------------------------------------------------------

type CopyTarget = 'endpoint' | 'secret' | 'connect'
type CopyState = 'idle' | 'copied' | 'failed'

const copyState = reactive<Record<CopyTarget, CopyState>>({
  endpoint: 'idle',
  secret: 'idle',
  connect: 'idle',
})

/** The status text of a copy button. Text, so colour never carries it alone. */
function copyStatus(target: CopyTarget): string {
  if (copyState[target] === 'failed') {
    return t('govue.mcp.copyFailed')
  }
  if (copyState[target] === 'copied') {
    return t(`govue.mcp.${target}.copied`)
  }
  return ''
}

/** A clipboard that is missing or refuses is a failure the person is told about. */
async function copy(target: CopyTarget, text: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(text)
    copyState[target] = 'copied'
  } catch {
    copyState[target] = 'failed'
  }
}

// --- Tokens ---------------------------------------------------------------

// The page clock of the token rows. A token that expires while the page stays
// open turns expired and gets its badge: one timer waits for the nearest expiry
// and moves the clock, and nothing ticks otherwise. An expired token that is not
// revoked still holds a slot on the server, so its row keeps the Revoke button.
const now = ref(Date.now())
let expiryTimer: ReturnType<typeof setTimeout> | undefined
// The longest delay a timer takes. A later expiry waits in several steps.
const LONGEST_DELAY = 2_147_483_647

function scheduleExpiry(): void {
  clearTimeout(expiryTimer)
  expiryTimer = undefined
  now.value = Date.now()
  const upcoming = props.tokens
    .filter((token) => tokenStatus(token, now.value) === 'active')
    .map((token) => Date.parse(token.expires))
    .filter((expires) => !Number.isNaN(expires))
  if (upcoming.length === 0) {
    return
  }
  const delay = Math.min(Math.min(...upcoming) - now.value, LONGEST_DELAY)
  expiryTimer = setTimeout(scheduleExpiry, delay)
}

// Mounted only, so a prerender starts no timer.
onMounted(scheduleExpiry)
watch(() => props.tokens, scheduleExpiry)
onBeforeUnmount(() => {
  clearTimeout(expiryTimer)
})

const statusKinds: Record<McpTokenStatus, BadgeKind> = {
  active: 'success',
  expired: 'warning',
  revoked: 'neutral',
}

function statusOf(token: McpToken): McpTokenStatus {
  return tokenStatus(token, now.value)
}

const tokensHeading = ref<HTMLElement | null>(null)

// The question about one token. The id and the name are all it holds.
const revoking = ref<{ id: string; name: string } | null>(null)
const asking = computed({
  get: () => revoking.value !== null,
  set: (open: boolean) => {
    if (!open) {
      revoking.value = null
    }
  },
})

// Which action the app last got decides where a problem shows: under the row or
// under the form that raised it.
const lastAction = ref<McpBusy>('mint')

function confirmRevoke(): void {
  if (!revoking.value) {
    return
  }
  const { id } = revoking.value
  revoking.value = null
  lastAction.value = 'revoke'
  emit('revoke', id)
}

// After a revoke the focus goes back to the list, whatever the outcome: the row
// the person acted on may be gone.
watch(
  () => props.busy,
  async (now, was) => {
    if (was === 'revoke' && now !== 'revoke') {
      await nextTick()
      tokensHeading.value?.focus()
    }
  },
)

// --- Mint -----------------------------------------------------------------

const name = ref('')
const nameError = ref<string>()
const chosenScope = ref('')
const chosenLifetime = ref('')

// A choice that the app no longer offers falls back to the default, so the
// form never sends a scope or a lifetime outside the lists.
const scope = computed(() =>
  props.scopes.some((s) => s.name === chosenScope.value)
    ? chosenScope.value
    : (props.scopes[0]?.name ?? ''),
)
const lifetime = computed(() => {
  const picked = Number(chosenLifetime.value)
  return props.lifetimes.includes(picked) ? picked : middleLifetime(props.lifetimes)
})

const scopeOptions = computed(() => props.scopes.map((s) => ({ value: s.name, label: s.label })))
const lifetimeOptions = computed(() =>
  props.lifetimes.map((days) => ({ value: String(days), label: daysText(days) })),
)

function daysText(days: number): string {
  return days === 1 ? t('govue.mcp.mint.days.one') : t('govue.mcp.mint.days.many', { n: days })
}

// The refusal describes the empty field. Once the person types, it is stale.
watch(name, () => {
  nameError.value = undefined
})

const minting = computed(() => props.busy === 'mint')
const canMint = computed(() => scope.value !== '' && lifetime.value !== undefined)

function submit(): void {
  const trimmed = name.value.trim()
  if (trimmed === '') {
    nameError.value = t('govue.account.error.required')
    return
  }
  nameError.value = undefined
  if (!canMint.value || lifetime.value === undefined || minting.value) {
    return
  }
  lastAction.value = 'mint'
  emit('mint', { name: trimmed, scope: scope.value, lifetime: lifetime.value })
}

// --- Secret ---------------------------------------------------------------

// The only state about the secret: whether the person closed the panel. The
// text itself stays in the prop, so hiding it takes it out of the page at once
// even before the app has dropped it.
const dismissed = ref(false)
const showSecret = computed(() => props.secret !== '' && !dismissed.value)
const secretInput = ref<{ $el?: unknown } | null>(null)

watch(
  () => props.secret,
  () => {
    dismissed.value = false
    copyState.secret = 'idle'
  },
)

watch(
  showSecret,
  async (shown) => {
    if (!shown) {
      copyState.secret = 'idle'
      return
    }
    // A mint went through: the form is ready for the next one, and the focus goes
    // to the secret, selected, so a keyboard copy works at once. The watch also
    // runs at mount, for a page that is built with a secret already set.
    name.value = ''
    await nextTick()
    const field: unknown = secretInput.value?.$el
    if (field instanceof HTMLInputElement) {
      field.focus()
      field.select()
    }
  },
  { immediate: true },
)

function hideSecret(): void {
  dismissed.value = true
  emit('secret-hidden')
}

// A route change or a close ends the page, and with it the secret: the app is
// told, so it drops its copy as well.
onBeforeUnmount(() => {
  if (showSecret.value) {
    emit('secret-hidden')
  }
})

// --- Connect --------------------------------------------------------------

const clientId = ref(mcpClientBlocks[0].id)
const block = computed(
  () => mcpClientBlocks.find((candidate) => candidate.id === clientId.value) ?? mcpClientBlocks[0],
)
const clientOptions = mcpClientBlocks.map((candidate) => ({
  value: candidate.id,
  label: `${candidate.name}: ${candidate.target}`,
}))
const blockText = computed(() => renderMcpClientBlock(block.value, props.endpoint))

// A copy status describes the text that was copied. When that text is no longer
// the one on screen, the status goes with it.
watch(blockText, () => {
  copyState.connect = 'idle'
})
watch(
  () => props.endpoint,
  () => {
    copyState.endpoint = 'idle'
  },
)
</script>

<template>
  <GovueCard as="section" :title="t('govue.mcp.title')" :heading-level="headingLevel">
    <div class="flex flex-col gap-6">
      <p class="text-base text-text">{{ t('govue.mcp.intro') }}</p>

      <!-- The endpoint -->
      <div class="flex flex-col gap-2">
        <GovueField :label="t('govue.mcp.endpoint.label')">
          <GovueInput :model-value="endpoint" readonly />
        </GovueField>
        <div class="flex flex-wrap items-center gap-3">
          <GovueButton @click="copy('endpoint', endpoint)">
            {{ t('govue.mcp.endpoint.copy') }}
          </GovueButton>
          <p role="status" class="text-sm text-text-muted">{{ copyStatus('endpoint') }}</p>
        </div>
      </div>

      <!-- The tools and the scopes, as the app wrote them -->
      <section v-if="tools.length > 0" class="flex flex-col gap-2">
        <component :is="subTag" class="text-base font-semibold text-text">
          {{ t('govue.mcp.tools.title') }}
        </component>
        <ul class="flex flex-col gap-1 text-base text-text">
          <li v-for="tool in tools" :key="tool.name">
            <code class="font-mono text-sm">{{ tool.name }}</code>
            <span class="text-text-muted"> {{ tool.description }}</span>
          </li>
        </ul>
      </section>

      <section v-if="scopes.length > 0" class="flex flex-col gap-2">
        <component :is="subTag" class="text-base font-semibold text-text">
          {{ t('govue.mcp.scopes.title') }}
        </component>
        <ul class="flex flex-col gap-1 text-base text-text">
          <li v-for="entry in scopes" :key="entry.name">
            <span class="font-medium">{{ entry.label }}</span>
            <span class="text-text-muted"> {{ entry.description }}</span>
          </li>
        </ul>
      </section>

      <!-- The tokens -->
      <section class="flex flex-col gap-2">
        <component
          :is="subTag"
          ref="tokensHeading"
          tabindex="-1"
          class="text-base font-semibold text-text"
        >
          {{ t('govue.mcp.tokens.title') }}
        </component>

        <p v-if="tokens.length === 0" class="text-base text-text-muted">
          {{ t('govue.mcp.tokens.empty') }}
        </p>
        <ul v-else class="flex flex-col divide-y divide-border">
          <li
            v-for="(token, index) in tokens"
            :key="token.id"
            class="flex flex-wrap items-center justify-between gap-3 py-2"
          >
            <div class="flex min-w-0 flex-col gap-0.5">
              <span :id="`mcp-token-${index}`" class="text-base font-medium text-text">
                {{ token.name }}
              </span>
              <span class="text-sm text-text-muted">
                {{ token.scope }}.
                {{ t('govue.mcp.tokens.created', { date: formatDay(token.created, locale) }) }}.
                {{ t('govue.mcp.tokens.expires', { date: formatDay(token.expires, locale) }) }}.
              </span>
            </div>
            <div class="flex items-center gap-3">
              <GovueBadge :kind="statusKinds[statusOf(token)]">
                {{ t(`govue.mcp.tokens.status.${statusOf(token)}`) }}
              </GovueBadge>
              <GovueButton
                v-if="statusOf(token) !== 'revoked'"
                variant="secondary"
                :disabled="busy === 'revoke'"
                :aria-describedby="`mcp-token-${index}`"
                @click="revoking = { id: token.id, name: token.name }"
              >
                {{ t('govue.mcp.revoke.submit') }}
              </GovueButton>
            </div>
          </li>
        </ul>

        <p role="status" class="text-sm text-text-muted">
          {{ busy === 'revoke' ? t('govue.mcp.revoke.busy') : '' }}
        </p>
        <p v-if="problem && lastAction === 'revoke'" role="alert" class="text-sm text-danger-text">
          {{ t(`govue.mcp.problem.${problem}`) }}
        </p>
      </section>

      <!-- The mint form, or the limit in its place -->
      <section class="flex flex-col gap-3">
        <component :is="subTag" class="text-base font-semibold text-text">
          {{ t('govue.mcp.mint.title') }}
        </component>

        <p v-if="limitReached" class="text-base text-text">
          {{ t('govue.mcp.mint.limit', { n: maxTokens }) }}
        </p>
        <form
          v-else
          class="flex flex-col gap-4"
          novalidate
          :aria-label="t('govue.mcp.mint.title')"
          :aria-busy="minting ? 'true' : undefined"
          @submit.prevent="submit"
        >
          <GovueField
            :label="t('govue.mcp.mint.name')"
            :error="nameError"
            required
            :disabled="minting"
          >
            <GovueInput v-model="name" autocomplete="off" />
          </GovueField>
          <GovueField :label="t('govue.mcp.mint.scope')" :disabled="minting">
            <GovueSelect
              :model-value="scope"
              :options="scopeOptions"
              @update:model-value="chosenScope = $event"
            />
          </GovueField>
          <GovueField :label="t('govue.mcp.mint.lifetime')" :disabled="minting">
            <GovueSelect
              :model-value="lifetime === undefined ? '' : String(lifetime)"
              :options="lifetimeOptions"
              @update:model-value="chosenLifetime = $event"
            />
          </GovueField>
          <div class="flex flex-wrap items-center gap-3">
            <GovueButton type="submit" variant="primary" :disabled="minting || !canMint">
              {{ t('govue.mcp.mint.submit') }}
            </GovueButton>
            <p role="status" class="text-sm text-text-muted">
              {{ minting ? t('govue.mcp.mint.busy') : '' }}
            </p>
          </div>
          <p v-if="problem && lastAction === 'mint'" role="alert" class="text-sm text-danger-text">
            <slot v-if="problem === 'tokenLimit'" name="token-limit" :max-tokens="maxTokens">
              {{ t('govue.mcp.problem.tokenLimit', { n: maxTokens }) }}
            </slot>
            <template v-else>{{ t(`govue.mcp.problem.${problem}`) }}</template>
          </p>
        </form>

        <!-- The secret, once. Nothing here is kept: the value is the prop. -->
        <div
          v-if="showSecret"
          class="flex flex-col gap-3 rounded-md border border-border-strong bg-surface p-4"
        >
          <GovueField :label="t('govue.mcp.secret.title')" :hint="t('govue.mcp.secret.warning')">
            <GovueInput ref="secretInput" :model-value="secret" readonly autocomplete="off" />
          </GovueField>
          <div class="flex flex-wrap items-center gap-3">
            <GovueButton variant="primary" @click="copy('secret', secret)">
              {{ t('govue.mcp.secret.copy') }}
            </GovueButton>
            <GovueButton @click="hideSecret">{{ t('govue.mcp.secret.done') }}</GovueButton>
          </div>
        </div>
        <p role="status" class="text-sm text-text-muted">
          {{ showSecret ? copyStatus('secret') : '' }}
        </p>
      </section>

      <!-- Connect a client -->
      <section class="flex flex-col gap-3">
        <component :is="subTag" class="text-base font-semibold text-text">
          {{ t('govue.mcp.connect.title') }}
        </component>
        <p class="text-base text-text">{{ t('govue.mcp.connect.intro') }}</p>
        <GovueField :label="t('govue.mcp.connect.client')">
          <GovueSelect v-model="clientId" :options="clientOptions" />
        </GovueField>
        <p v-if="block.tokenSource === 'env'" class="text-sm text-text-muted">
          {{ t('govue.mcp.connect.envHint', { name: MCP_TOKEN_VARIABLE }) }}
        </p>
        <!-- Focusable, so a keyboard can scroll a line that is wider than the
             page. The text is selectable for a copy by hand. -->
        <pre
          tabindex="0"
          class="overflow-x-auto rounded-md border border-border bg-bg-subtle p-3 font-mono text-sm text-text"
        ><code>{{ blockText }}</code></pre>
        <div class="flex flex-wrap items-center gap-3">
          <GovueButton @click="copy('connect', blockText)">
            {{ t('govue.mcp.connect.copy') }}
          </GovueButton>
          <p role="status" class="text-sm text-text-muted">{{ copyStatus('connect') }}</p>
        </div>
      </section>
    </div>

    <GovueConfirmDialog
      v-model:open="asking"
      :title="t('govue.mcp.revoke.dialogTitle')"
      :message="t('govue.mcp.revoke.dialogMessage', { name: revoking?.name ?? '' })"
      :subject="revoking?.name ?? ''"
      :confirm-label="t('govue.mcp.revoke.confirm')"
      @confirm="confirmRevoke"
    />
  </GovueCard>
</template>
