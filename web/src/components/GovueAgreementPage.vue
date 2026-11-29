<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { useId } from 'vue'

import { useGovueText } from '../i18n/plugin'
import GovueBadge from './GovueBadge.vue'
import GovueLegalPage from './GovueLegalPage.vue'

/** One party of the agreement. The site writes every text. */
export interface AgreementParty {
  /** What the party is in the agreement, such as the controller. */
  role: string
  name: string
  /** Further lines under the name, such as an address. One line each. */
  lines?: readonly string[]
}

/** One numbered section. The number comes from the position in the list. */
export interface AgreementSection {
  heading: string
  /** The clauses of the section, numbered `<section>.<clause>`. Plain text. */
  clauses?: readonly string[]
}

/** One open point of the agreement that the parties still have to settle. */
export interface AgreementNote {
  /** Where it applies, such as `Section 3`. Shown as a badge. */
  ref?: string
  text: string
}

// An agreement document on the legal page shell: the one h1, then the
// parties, the numbered sections and the open notes, each under its own h2.
// The text is the site's own and arrives as data, plain and escaped. govue
// ships no agreement text. A block with no entries is left out. The default
// slot sits after the sections and before the notes, for what the lists do
// not cover. Its headings start at h2.

const props = withDefaults(
  defineProps<{
    /** The numbered sections, in order. */
    sections: readonly AgreementSection[]
    parties?: readonly AgreementParty[]
    notes?: readonly AgreementNote[]
    /** The h1. Defaults to the catalogue's title of the agreement page. */
    title?: string
    /** The h2 above the parties. Defaults to the catalogue's. */
    partiesHeading?: string
    /** The h2 above the notes. Defaults to the catalogue's. */
    notesHeading?: string
    /** Where the back link goes. Defaults to the start page of the language. */
    backHref?: string
    /** The back link text. Defaults to the catalogue's. */
    backLabel?: string
    /** Render the skip link. Leave it off when the site's layout has one. */
    skipLink?: boolean
    /** Show the language switch. It needs the language layer. */
    languageSwitch?: boolean
    /** Goes to the page of another language, see GovueLegalPage. */
    navigate?: (path: string) => void
  }>(),
  {
    parties: () => [],
    notes: () => [],
    title: undefined,
    partiesHeading: undefined,
    notesHeading: undefined,
    backHref: undefined,
    backLabel: undefined,
    skipLink: true,
    languageSwitch: true,
    navigate: undefined,
  },
)

const { t } = useGovueText()

const partiesId = useId()
const notesId = useId()
const sectionId = useId()
</script>

<template>
  <GovueLegalPage
    page="agreement"
    :title="props.title"
    :back-href="props.backHref"
    :back-label="props.backLabel"
    :skip-link="props.skipLink"
    :language-switch="props.languageSwitch"
    :navigate="props.navigate"
  >
    <section
      v-if="props.parties.length > 0"
      :aria-labelledby="partiesId"
      class="flex flex-col gap-3"
      data-agreement="parties"
    >
      <h2 :id="partiesId" class="text-xl font-semibold text-text">
        {{ props.partiesHeading ?? t('govue.agreement.parties') }}
      </h2>
      <ul class="grid gap-4 sm:grid-cols-2">
        <li
          v-for="(party, index) in props.parties"
          :key="index"
          class="flex flex-col gap-1 rounded-lg border border-border bg-surface p-4 text-text"
        >
          <span class="text-sm text-text-muted">{{ party.role }}</span>
          <span class="font-semibold">{{ party.name }}</span>
          <span v-for="(line, lineIndex) in party.lines ?? []" :key="lineIndex">{{ line }}</span>
        </li>
      </ul>
    </section>

    <section
      v-for="(section, index) in props.sections"
      :key="index"
      :aria-labelledby="`${sectionId}-${index + 1}`"
      class="flex flex-col gap-3"
      data-agreement="section"
    >
      <h2 :id="`${sectionId}-${index + 1}`" class="text-xl font-semibold text-text">
        <span class="text-text-muted">{{ index + 1 }}.</span> {{ section.heading }}
      </h2>
      <ol v-if="(section.clauses ?? []).length > 0" class="flex flex-col gap-2">
        <li
          v-for="(clause, clauseIndex) in section.clauses"
          :key="clauseIndex"
          class="flex gap-3 text-base text-text"
        >
          <span class="shrink-0 text-text-muted tabular-nums">
            {{ index + 1 }}.{{ clauseIndex + 1 }}
          </span>
          <span>{{ clause }}</span>
        </li>
      </ol>
    </section>

    <slot />

    <section
      v-if="props.notes.length > 0"
      :aria-labelledby="notesId"
      class="flex flex-col gap-3"
      data-agreement="notes"
    >
      <h2 :id="notesId" class="text-xl font-semibold text-text">
        {{ props.notesHeading ?? t('govue.agreement.notes') }}
      </h2>
      <ul class="flex flex-col gap-2">
        <li
          v-for="(note, index) in props.notes"
          :key="index"
          class="flex flex-wrap items-start gap-3 rounded-lg bg-bg-subtle p-3 text-base text-text"
        >
          <GovueBadge v-if="note.ref" kind="warning">{{ note.ref }}</GovueBadge>
          <span>{{ note.text }}</span>
        </li>
      </ul>
    </section>
  </GovueLegalPage>
</template>
