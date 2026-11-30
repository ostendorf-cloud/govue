<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { createClient } from '../src/api/client'
import GovueEmailConfirm from '../src/components/GovueEmailConfirm.vue'
import GovueFooter from '../src/components/GovueFooter.vue'
import GovuePage from '../src/components/GovuePage.vue'
import GovueSkipLink from '../src/components/GovueSkipLink.vue'
import { useLanguage } from '../src/i18n/plugin'
import { FakeAccountServer } from './accountPageServerFake'
import ExampleHeader from './ExampleHeader.vue'

// The session-less page behind the link of the confirmation mail. It needs no
// login. The fake accepts the token `mail-token` once: open this page with
// `?token=mail-token`.
const client = createClient({ fetch: new FakeAccountServer().fetch })
const { locale } = useLanguage()
</script>

<template>
  <GovueSkipLink />
  <ExampleHeader path="/confirm-email" />
  <GovuePage title="govue example">
    <p class="mb-6 text-sm text-text-muted">
      {{
        locale === 'de'
          ? 'Öffne diese Seite mit ?token=mail-token, der Attrappe genügt dieses Zeichen.'
          : 'Open this page with ?token=mail-token, the fake accepts that token.'
      }}
    </p>
    <GovueEmailConfirm :client="client" />
  </GovuePage>
  <GovueFooter :legal="['imprint', 'privacy', 'terms']" />
</template>
