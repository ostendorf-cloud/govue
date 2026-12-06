<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { computed, Fragment, h } from 'vue'

import { useLanguage } from '../src/i18n/plugin'
import { operatorLines, type OperatorSource } from './operator'

// The operator of the example's imprint and privacy page: the tokens of
// operator.Fill in the prerender, the values in the browser. Both give the
// same text, which web/example/operatorBlock.test.ts checks against the
// output of Fill.

const props = defineProps<{ source: OperatorSource }>()

const { locale } = useLanguage()

const lines = computed(() => operatorLines(props.source, locale.value))

// A render function, not markup: the tokens must touch the line on both
// sides, so operator.Fill removes the whole line and no space is left, and a
// formatter would put whitespace between them in a template.
function Lines() {
  return lines.value.map((line) =>
    h(Fragment, { key: line.key }, [
      line.begin,
      line.show
        ? h('p', line.href ? [line.prefix, h('a', { href: line.href }, line.text)] : line.text)
        : null,
      line.end,
    ]),
  )
}
</script>

<template>
  <address data-operator class="text-base not-italic text-text"><Lines /></address>
</template>
