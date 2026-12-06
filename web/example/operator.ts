// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

/**
 * The operator block of the example's imprint and privacy page. govue ships
 * no such block: the markup is the site's. The example shows the two ways a
 * page gets the operator.
 *
 *   - At build time the prerender writes the tokens of `operator.Fill`, and
 *     the Go server fills them when it starts. A visitor without JavaScript
 *     reads the operator in the HTML.
 *   - In the browser the page renders the same block from the values of the
 *     meta tag that `operator.Inject` fills. The text is the filled text.
 *
 * The prerender writes the tokens only with `OPERATOR_PAGES=true`, the same
 * switch the Go example reads at start, because a page with tokens served
 * without `Fill` would show the raw tokens.
 */

/** The operator as the JSON names of the Go `operator.Operator` give it. */
export interface OperatorFacts {
  name: string
  street: string
  postalCode: string
  city: string
  email: string
  country?: string
  phone?: string
  representative?: string
  register?: string
  vatId?: string
  contentResponsible?: string
  dataProtection?: string
}

/** The optional JSON names, each of which has a line of its own. */
export type OptionalKey = Exclude<
  keyof OperatorFacts,
  'name' | 'street' | 'postalCode' | 'city' | 'email'
>

/** What the block renders: the tokens for the prerender, or the values. */
export type OperatorSource = 'tokens' | OperatorFacts

/** One line of the block. begin and end are empty unless it renders tokens. */
export interface OperatorLine {
  key: string
  text: string
  show: boolean
  begin: string
  end: string
}

const TOKEN_PREFIX = '__GOVUE_OPERATOR_'

/** upperSnake turns a JSON name such as vatId into VAT_ID, as `Fill` names it. */
function upperSnake(name: string): string {
  return name.replace(/[A-Z]/g, (c) => `_${c}`).toUpperCase()
}

/** fieldToken is the token `Fill` replaces with the value of a field. */
export function fieldToken(name: keyof OperatorFacts): string {
  return `${TOKEN_PREFIX}${upperSnake(name)}__`
}

/** The labels of the optional lines and of the email, per language. */
const LABELS: Record<'de' | 'en', Record<OptionalKey | 'email', string>> = {
  de: {
    email: 'E-Mail',
    country: '',
    phone: 'Telefon',
    representative: 'Vertreten durch',
    register: 'Registereintrag',
    vatId: 'USt-IdNr.',
    contentResponsible: 'Verantwortlich für den Inhalt',
    dataProtection: 'Datenschutz',
  },
  en: {
    email: 'Email',
    country: '',
    phone: 'Phone',
    representative: 'Represented by',
    register: 'Register entry',
    vatId: 'VAT ID',
    contentResponsible: 'Responsible for the content',
    dataProtection: 'Data protection',
  },
}

/**
 * operatorLines is the block as lines, in the order of the page. With tokens
 * every line renders and an optional one sits between its begin and end
 * token. With values an optional line renders only when it is set.
 */
export function operatorLines(source: OperatorSource, locale: string): OperatorLine[] {
  const labels = LABELS[locale === 'de' ? 'de' : 'en']
  const tokens = source === 'tokens'
  const value = (name: keyof OperatorFacts): string =>
    tokens ? fieldToken(name) : (source[name] ?? '')
  const labelled = (label: string, text: string): string => (label ? `${label}: ${text}` : text)

  const required = (key: string, text: string): OperatorLine => ({
    key,
    text,
    show: true,
    begin: '',
    end: '',
  })
  const optional = (name: OptionalKey): OperatorLine => {
    const key = upperSnake(name)
    return {
      key: name,
      text: labelled(labels[name], value(name)),
      show: tokens || value(name) !== '',
      begin: tokens ? `${TOKEN_PREFIX}BEGIN_${key}__` : '',
      end: tokens ? `${TOKEN_PREFIX}END_${key}__` : '',
    }
  }

  return [
    required('name', value('name')),
    optional('representative'),
    required('street', value('street')),
    required('place', `${value('postalCode')} ${value('city')}`),
    optional('country'),
    required('email', labelled(labels.email, value('email'))),
    optional('phone'),
    optional('register'),
    optional('vatId'),
    optional('contentResponsible'),
    optional('dataProtection'),
  ]
}
