<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import {
  computed,
  inject,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
  useAttrs,
  useId,
  watch,
} from 'vue'

import { formResetKey } from '../composables/formReset'
import { languageKey, useGovueText } from '../i18n/plugin'
import { fieldKey } from './field'
import { acceptLabels, formatBytes, matchesAccept, type FileRejection } from './fileInput'

// The hint and the message sit next to the control, so the wrapper div is not
// what a caller addresses: a name or a describedby belongs on the input itself.
// A caller's `aria-describedby` is merged with the ids of the field, the hint
// and the refusal, never replaced by them.
defineOptions({ inheritAttrs: false })

const props = withDefaults(
  defineProps<{
    /** The `accept` list of a native file input: `image/png`, `image/*`, `.pdf`. */
    accept?: string
    /** The largest file in bytes. A larger one is turned down before any send. */
    maxSize?: number
    /** Set by the surrounding field; only pass it for a standalone input. */
    invalid?: boolean
    disabled?: boolean
  }>(),
  { accept: undefined, maxSize: undefined },
)

const emit = defineEmits<{
  /** A file was turned down because of its type or its size. */
  reject: [file: File, reason: FileRejection]
}>()

/** The chosen file, or null. A turned down file never lands here. */
const model = defineModel<File | null>({ default: null })

const field = inject(fieldKey, undefined)
const formResets = inject(formResetKey, undefined)
const language = inject(languageKey, null)
const { t } = useGovueText()

const input = ref<HTMLInputElement>()
const rejection = ref<FileRejection>()

const hintId = useId()
const rejectionId = useId()

const invalid = computed(
  () => props.invalid || Boolean(field?.invalid.value) || rejection.value !== undefined,
)
const disabled = computed(() => props.disabled || Boolean(field?.disabled.value))

const locale = computed(() => language?.locale.value ?? 'en')

// What the control accepts, in words. It is always shown: the visitor should
// know the limits before choosing, not only after a refusal.
const hint = computed(() => {
  const parts: string[] = []
  const types = acceptLabels(props.accept)
  if (types.length > 0) {
    parts.push(t('govue.fileInput.accepted', { types: types.join(', ') }))
  }
  if (props.maxSize !== undefined) {
    parts.push(t('govue.fileInput.maxSize', { size: formatBytes(props.maxSize, locale.value) }))
  }
  return parts.join(' ')
})

const rejectionText = computed(() => {
  if (rejection.value === 'type') {
    return t('govue.fileInput.wrongType')
  }
  if (rejection.value === 'size') {
    return t('govue.fileInput.tooLarge', { size: formatBytes(props.maxSize ?? 0, locale.value) })
  }
  return ''
})

const attrs = useAttrs()

// A function, not a computed: attrs are not reactive, and the render that
// calls it runs again whenever the caller changes one.
function describedBy(): string | undefined {
  const ids = [
    attrs['aria-describedby'] as string | undefined,
    field?.describedBy.value,
    hint.value ? hintId : undefined,
    rejection.value ? rejectionId : undefined,
  ].filter((id): id is string => Boolean(id))
  return ids.length > 0 ? ids.join(' ') : undefined
}

// The refusal is the component's own state, and a model that stays null gives
// the owner no way to say it was reset. The owner's signals are read instead:
// a new file in the model, or the field dropping its error. A refusal in the
// same turn as that error going away is not a reset.
let refusedNow = false

function onChange(event: Event) {
  const target = event.target as HTMLInputElement
  const file = target.files?.[0]
  // An empty list is the picker closed without a file: the old choice is gone.
  if (!file) {
    rejection.value = undefined
    model.value = null
    return
  }
  const reason: FileRejection | undefined = !matchesAccept(file, props.accept)
    ? 'type'
    : props.maxSize !== undefined && file.size > props.maxSize
      ? 'size'
      : undefined
  if (reason) {
    rejection.value = reason
    // The native input keeps showing the name of a file the model refused.
    target.value = ''
    model.value = null
    emit('reject', file, reason)
    refusedNow = true
    void nextTick(() => {
      refusedNow = false
    })
    return
  }
  rejection.value = undefined
  model.value = file
}

// A form that resets or clears its value empties the native input too.
watch(model, (file) => {
  if (file === null && input.value) {
    input.value.value = ''
  }
  // The owner set a file: whatever was refused before is history.
  if (file !== null) {
    rejection.value = undefined
  }
})

// A reset of the form clears the error of the field, and the refusal goes with it.
watch(
  () => field?.invalid.value,
  (now, before) => {
    if (before && !now && !refusedNow) {
      rejection.value = undefined
    }
  },
)

// A reset of `useForm` leaves a null model and a field without an error as they
// were, so the form's own count of resets is the signal. It also covers a
// refusal that shows while the field still carries another error.
watch(
  () => formResets?.value,
  () => {
    rejection.value = undefined
  },
)

// A native reset of the surrounding form, `form.reset()` or a reset button,
// empties the input itself. The model and the refusal follow.
let form: HTMLFormElement | null = null

function onFormReset() {
  rejection.value = undefined
  model.value = null
}

onMounted(() => {
  form = input.value?.form ?? null
  form?.addEventListener('reset', onFormReset)
})

onBeforeUnmount(() => {
  form?.removeEventListener('reset', onFormReset)
})

const classes = computed(() => [
  'w-full min-h-11 rounded-md border bg-surface p-1.5 text-base text-text transition-colors',
  'file:mr-3 file:h-8 file:rounded-md file:border-0 file:bg-accent-strong file:px-3',
  'file:text-sm file:font-medium file:text-accent-on hover:file:bg-accent-strong-hover',
  invalid.value ? 'border-danger-strong' : 'border-border-strong hover:border-accent',
  disabled.value ? 'cursor-not-allowed opacity-60' : '',
])
</script>

<template>
  <div class="flex flex-col gap-1.5">
    <input
      :id="field?.id"
      ref="input"
      v-bind="$attrs"
      type="file"
      :class="classes"
      :accept="accept"
      :disabled="disabled || undefined"
      :required="field?.required.value || undefined"
      :aria-describedby="describedBy()"
      :aria-invalid="invalid ? 'true' : undefined"
      @change="onChange"
    />

    <p v-if="hint" :id="hintId" class="text-sm text-text-muted">{{ hint }}</p>

    <!-- role="alert" announces the refusal the moment it appears, like the
         error line of a field. -->
    <p v-if="rejection" :id="rejectionId" class="text-sm text-danger-text" role="alert">
      {{ rejectionText }}
    </p>
  </div>
</template>
