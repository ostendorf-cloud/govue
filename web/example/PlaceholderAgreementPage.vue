<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { computed } from 'vue'

import GovueAgreementPage, {
  type AgreementNote,
  type AgreementParty,
  type AgreementSection,
} from '../src/components/GovueAgreementPage.vue'
import GovueFooter from '../src/components/GovueFooter.vue'
import { useLanguage } from '../src/i18n/plugin'

// The example's agreement page. The text is a placeholder that says so. A
// real site writes its own agreement, reviewed by its owner. govue ships none.

const { locale } = useLanguage()

interface Placeholder {
  parties: AgreementParty[]
  sections: AgreementSection[]
  notes: AgreementNote[]
}

const placeholder = computed<Placeholder>(() =>
  locale.value === 'de'
    ? {
        parties: [
          { role: 'Platzhalter für Partei A', name: 'Beispiel GmbH', lines: ['Musterstraße 1'] },
          { role: 'Platzhalter für Partei B', name: 'Muster AG' },
        ],
        sections: [
          {
            heading: 'Platzhalter',
            clauses: [
              'Dies ist ein Platzhalter und kein rechtlicher Text.',
              'Eine Website schreibt hier ihre eigene Vereinbarung.',
            ],
          },
          { heading: 'Weiterer Platzhalter', clauses: ['Auch dieser Abschnitt ist erfunden.'] },
        ],
        notes: [{ ref: 'Abschnitt 1', text: 'Dieser Hinweis ist ein Platzhalter.' }],
      }
    : {
        parties: [
          { role: 'Placeholder for party A', name: 'Example Inc.', lines: ['1 Sample Street'] },
          { role: 'Placeholder for party B', name: 'Sample Ltd.' },
        ],
        sections: [
          {
            heading: 'Placeholder',
            clauses: [
              'This is a placeholder and no legal text.',
              'A site writes its own agreement here.',
            ],
          },
          { heading: 'Another placeholder', clauses: ['This section is made up as well.'] },
        ],
        notes: [{ ref: 'Section 1', text: 'This note is a placeholder.' }],
      },
)
</script>

<template>
  <GovueAgreementPage
    :parties="placeholder.parties"
    :sections="placeholder.sections"
    :notes="placeholder.notes"
  />
  <GovueFooter :legal="['imprint', 'privacy', 'terms']" />
</template>
