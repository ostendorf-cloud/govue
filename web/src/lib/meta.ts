// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

/**
 * readMeta returns the content of the meta tag called `name`, or `undefined`.
 *
 * It is the one reader of a deployment value that the Go function
 * `frontend.InjectMeta` wrote into the page shell as
 * `<meta name="name" content="value">`. The browser has already undone the
 * HTML escaping, so the result is the value as the deployment configured it.
 * The value is public: it is part of every page served, never a secret.
 *
 * `undefined` means no value: the tag is missing, because the deployment left
 * the value out and `InjectMeta` injected nothing, or its content is empty.
 * The first tag of that name wins. Without a document, on the server or in a
 * prerender, there is nothing to read and the result is `undefined`.
 *
 * ```ts
 * const websiteId = readMeta('analytics-website-id')
 * if (websiteId) startTracking(websiteId)
 * ```
 */
export function readMeta(name: string): string | undefined {
  if (typeof document === 'undefined') return undefined
  // A loop over the tags and not a selector: the name needs no CSS escaping.
  for (const tag of document.head.querySelectorAll('meta[name]')) {
    if (tag.getAttribute('name') !== name) continue
    const content = tag.getAttribute('content')
    return content ? content : undefined
  }
  return undefined
}
