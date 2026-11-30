<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { createClient } from '../src/api/client'
import GovueDeleteRevoke from '../src/components/GovueDeleteRevoke.vue'
import GovueFooter from '../src/components/GovueFooter.vue'
import GovuePage from '../src/components/GovuePage.vue'
import GovueSkipLink from '../src/components/GovueSkipLink.vue'
import { useLanguage } from '../src/i18n/plugin'
import { FakeAccountServer } from './accountPageServerFake'
import ExampleHeader from './ExampleHeader.vue'

// The session-less page behind the link of the deletion notice mail. It needs
// no login. The fake accepts the token `revoke-token` once: open this page with
// `?token=revoke-token`.
const client = createClient({ fetch: new FakeAccountServer().fetch })
const { locale } = useLanguage()
</script>

<template>
  <GovueSkipLink />
  <ExampleHeader path="/cancel-deletion" />
  <GovuePage title="govue example">
    <p class="mb-6 text-sm text-text-muted">
      {{
        locale === 'de'
          ? 'Öffne diese Seite mit ?token=revoke-token, der Attrappe genügt dieses Zeichen.'
          : 'Open this page with ?token=revoke-token, the fake accepts that token.'
      }}
    </p>
    <GovueDeleteRevoke :client="client" />
  </GovuePage>
  <GovueFooter :legal="['imprint', 'privacy', 'terms']" />
</template>
