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

/**
 * One line of the block. begin and end are empty unless it renders tokens.
 * A line with an href renders prefix, then a link with text, and a line
 * without one renders text alone.
 */
export interface OperatorLine {
  key: string
  prefix: string
  text: string
  href: string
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

/** The names of the derived tokens of `Fill`, which have no line. */
export type DerivedKey = 'EMAIL_HREF' | 'PHONE_HREF' | 'CONTENT_RESPONSIBLE_OR_NAME'

/** derivedToken is the token `Fill` replaces with a value derived from the fields. */
export function derivedToken(key: DerivedKey): string {
  return `${TOKEN_PREFIX}${key}__`
}

/**
 * emailHref is what `__GOVUE_OPERATOR_EMAIL_HREF__` becomes: `mailto:` and the
 * address with every byte but letters, digits, `-._~` and `@` percent encoded.
 */
export function emailHref(email: string): string {
  let out = ''
  for (const byte of new TextEncoder().encode(email)) {
    const c = String.fromCharCode(byte)
    out += /[A-Za-z0-9\-._~@]/.test(c) ? c : `%${byte.toString(16).toUpperCase().padStart(2, '0')}`
  }
  return `mailto:${out}`
}

/**
 * phoneHref is what `__GOVUE_OPERATOR_PHONE_HREF__` becomes: `tel:` and the
 * ASCII digits of the phone, a leading `+` kept. `Fill` refuses a phone with no
 * digit, so here it is an empty string.
 */
export function phoneHref(phone: string): string {
  const digits = phone.replace(/[^0-9]/g, '')
  return digits === '' ? '' : `tel:${phone.startsWith('+') ? '+' : ''}${digits}`
}

/** contentResponsibleOrName is what `__GOVUE_OPERATOR_CONTENT_RESPONSIBLE_OR_NAME__` becomes. */
export function contentResponsibleOrName(facts: OperatorFacts): string {
  return facts.contentResponsible || facts.name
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
    prefix: '',
    text,
    href: '',
    show: true,
    begin: '',
    end: '',
  })
  // A link line: the label, then the value as the text of a link. With tokens
  // the target is the derived token, with values it is what Fill writes.
  const link = (
    label: string,
    text: string,
    href: string,
  ): Pick<OperatorLine, 'prefix' | 'text' | 'href'> => ({
    prefix: label ? `${label}: ` : '',
    text,
    href,
  })
  const optional = (name: OptionalKey, href?: string): OperatorLine => {
    const key = upperSnake(name)
    return {
      key: name,
      ...(href === undefined
        ? { prefix: '', text: labelled(labels[name], value(name)), href: '' }
        : link(labels[name], value(name), href)),
      show: tokens || value(name) !== '',
      begin: tokens ? `${TOKEN_PREFIX}BEGIN_${key}__` : '',
      end: tokens ? `${TOKEN_PREFIX}END_${key}__` : '',
    }
  }
  const mailHref = tokens ? derivedToken('EMAIL_HREF') : emailHref(source.email)
  const telHref = tokens ? derivedToken('PHONE_HREF') : phoneHref(source.phone ?? '')
  // The content responsible falls back to the name, so the line always shows.
  const responsible = tokens
    ? derivedToken('CONTENT_RESPONSIBLE_OR_NAME')
    : contentResponsibleOrName(source)

  return [
    required('name', value('name')),
    optional('representative'),
    required('street', value('street')),
    required('place', `${value('postalCode')} ${value('city')}`),
    optional('country'),
    {
      ...required('email', ''),
      ...link(labels.email, value('email'), mailHref),
    },
    optional('phone', telHref),
    optional('register'),
    optional('vatId'),
    required('contentResponsible', labelled(labels.contentResponsible, responsible)),
    optional('dataProtection'),
  ]
}
