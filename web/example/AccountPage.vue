<script setup lang="ts">
// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { createClient } from '../src/api/client'
import GovueAccountView from '../src/components/GovueAccountView.vue'
import GovueFooter from '../src/components/GovueFooter.vue'
import GovuePage from '../src/components/GovuePage.vue'
import GovueSkipLink from '../src/components/GovueSkipLink.vue'
import { useLanguage } from '../src/i18n/plugin'
import { FAKE_PASSWORD, FakeAccountServer } from './accountPageServerFake'
import ExampleHeader from './ExampleHeader.vue'

// The example's account page: the view against the fake of the account routes,
// so it works without a server. A site passes the client of createClient with
// its csrfToken and its onUnauthenticated hook instead.
const client = createClient({ fetch: new FakeAccountServer().fetch })
const { locale } = useLanguage()
</script>

<template>
  <GovueSkipLink />
  <ExampleHeader path="/account" />
  <GovuePage title="govue example">
    <p class="mb-6 text-sm text-text-muted">
      {{
        locale === 'de'
          ? 'Beispielkonto gegen eine Attrappe. Das Passwort lautet:'
          : 'Example account against a fake server. The password is:'
      }}
      <code>{{ FAKE_PASSWORD }}</code>
    </p>
    <GovueAccountView :client="client" />
  </GovuePage>
  <GovueFooter :legal="['imprint', 'privacy', 'terms']" />
</template>
