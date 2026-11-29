// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import type { InjectionKey, Ref } from 'vue'

/**
 * A counter that `useForm` raises on every `reset`, provided to the components
 * below the component that called `useForm`. A control that keeps state of its
 * own, such as the refusal of `GovueFileInput`, cannot see a reset that leaves
 * its model unchanged: it reads this instead.
 */
export const formResetKey: InjectionKey<Readonly<Ref<number>>> = Symbol('govue-form-reset')
