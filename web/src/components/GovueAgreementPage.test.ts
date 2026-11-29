// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { render, screen, within } from '@testing-library/vue'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { createGovueI18n } from '../i18n/plugin'
import GovueAgreementPage, {
  type AgreementNote,
  type AgreementParty,
  type AgreementSection,
} from './GovueAgreementPage.vue'

function withLocale(locale: string) {
  return { global: { plugins: [createGovueI18n({ locale })] } }
}

const parties: AgreementParty[] = [
  { role: 'Controller', name: 'Example Corp', lines: ['Street 1', '12345 Town'] },
  { role: 'Processor', name: 'Sample Ltd' },
]

const sections: AgreementSection[] = [
  { heading: 'Subject matter', clauses: ['First clause.', 'Second clause.'] },
  { heading: 'Duration', clauses: ['Third clause.'] },
  { heading: 'Closing' },
]

const notes: AgreementNote[] = [
  { ref: 'Section 2', text: 'The term is still open.' },
  { text: 'A note without a reference.' },
]

beforeEach(() => {
  localStorage.clear()
})

describe('GovueAgreementPage', () => {
  it('has one h1 and puts the parties, the sections and the notes under h2, in order', () => {
    render(GovueAgreementPage, {
      ...withLocale('en'),
      props: { title: 'Data processing agreement', parties, sections, notes },
    })
    const h1 = screen.getAllByRole('heading', { level: 1 })
    expect(h1).toHaveLength(1)
    expect(h1[0]).toHaveTextContent('Data processing agreement')
    expect(screen.queryAllByRole('heading', { level: 3 })).toHaveLength(0)
    expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent?.trim())).toEqual([
      'Parties',
      '1. Subject matter',
      '2. Duration',
      '3. Closing',
      'Open notes',
    ])
  })

  it('names every block by its heading', () => {
    render(GovueAgreementPage, {
      ...withLocale('en'),
      props: { parties, sections, notes },
    })
    expect(screen.getByRole('region', { name: 'Parties' })).toBeInTheDocument()
    expect(screen.getByRole('region', { name: '1. Subject matter' })).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Open notes' })).toBeInTheDocument()
  })

  it('numbers the sections and their clauses by position', () => {
    render(GovueAgreementPage, { ...withLocale('en'), props: { sections } })
    const second = screen.getByRole('region', { name: '2. Duration' })
    const items = within(second).getAllByRole('listitem')
    expect(items).toHaveLength(1)
    expect(items[0]).toHaveTextContent('2.1')
    expect(items[0]).toHaveTextContent('Third clause.')
    const first = within(screen.getByRole('region', { name: '1. Subject matter' }))
    const rows = first
      .getAllByRole('listitem')
      .map((li) => [li.children[0]?.textContent?.trim(), li.children[1]?.textContent?.trim()])
    expect(rows).toEqual([
      ['1.1', 'First clause.'],
      ['1.2', 'Second clause.'],
    ])
  })

  it('shows each party with its role, name and lines', () => {
    render(GovueAgreementPage, { ...withLocale('en'), props: { parties, sections } })
    const block = within(screen.getByRole('region', { name: 'Parties' }))
    const items = block.getAllByRole('listitem')
    expect(items).toHaveLength(2)
    expect(items[0]).toHaveTextContent('Controller')
    expect(items[0]).toHaveTextContent('Example Corp')
    expect(items[0]).toHaveTextContent('Street 1')
    expect(items[0]).toHaveTextContent('12345 Town')
    expect(items[1]).toHaveTextContent('Processor')
    expect(items[1]).toHaveTextContent('Sample Ltd')
  })

  it('lists the notes, with a badge for the reference only when there is one', () => {
    render(GovueAgreementPage, { ...withLocale('en'), props: { sections, notes } })
    const items = within(screen.getByRole('region', { name: 'Open notes' })).getAllByRole(
      'listitem',
    )
    expect(items).toHaveLength(2)
    expect(items[0]).toHaveTextContent('Section 2')
    expect(items[0]).toHaveTextContent('The term is still open.')
    expect(items[1]).toHaveTextContent('A note without a reference.')
    expect(items[1]).not.toHaveTextContent('Section')
    // The note without a reference has no badge element, not an empty one.
    expect(items[0].children).toHaveLength(2)
    expect(items[1].children).toHaveLength(1)
  })

  it('leaves the parties and the notes out when there are none', () => {
    render(GovueAgreementPage, { ...withLocale('en'), props: { sections } })
    expect(screen.queryByRole('region', { name: 'Parties' })).toBeNull()
    expect(screen.queryByRole('region', { name: 'Open notes' })).toBeNull()
    expect(screen.getAllByRole('heading', { level: 2 })).toHaveLength(sections.length)
  })

  it('takes the h1, the block headings and the back link as overrides', () => {
    render(GovueAgreementPage, {
      ...withLocale('en'),
      props: {
        title: 'Own title',
        partiesHeading: 'Contracting parties',
        notesHeading: 'To settle',
        backHref: '/en/app',
        backLabel: 'To the app',
        parties,
        sections,
        notes,
      },
    })
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Own title')
    expect(screen.getByRole('heading', { level: 2, name: 'Contracting parties' })).toBeVisible()
    expect(screen.getByRole('heading', { level: 2, name: 'To settle' })).toBeVisible()
    expect(screen.getByRole('link', { name: 'To the app' })).toHaveAttribute('href', '/en/app')
  })

  it.each([
    ['de', 'Vereinbarung', 'Parteien', 'Offene Hinweise', 'Zurück zur Startseite', '/de/'],
    ['en', 'Agreement', 'Parties', 'Open notes', 'Back to the start page', '/en/'],
  ])(
    'reads the catalogue in %s when the site gives no override',
    (locale, title, partiesHeading, notesHeading, back, home) => {
      render(GovueAgreementPage, { ...withLocale(locale), props: { parties, sections, notes } })
      expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(title)
      expect(screen.getByRole('heading', { level: 2, name: partiesHeading })).toBeVisible()
      expect(screen.getByRole('heading', { level: 2, name: notesHeading })).toBeVisible()
      expect(screen.getByRole('link', { name: back })).toHaveAttribute('href', home)
    },
  )

  it('puts the default slot after the sections and before the notes', () => {
    render(GovueAgreementPage, {
      ...withLocale('en'),
      props: { parties, sections, notes },
      slots: { default: '<section data-testid="annex"><h2>Annex</h2></section>' },
    })
    const annex = screen.getByTestId('annex')
    const closing = screen.getByRole('region', { name: '3. Closing' })
    const open = screen.getByRole('region', { name: 'Open notes' })
    expect(Boolean(closing.compareDocumentPosition(annex) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(
      true,
    )
    expect(Boolean(annex.compareDocumentPosition(open) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(
      true,
    )
  })

  it('renders every text as text, never as markup', () => {
    const { container } = render(GovueAgreementPage, {
      ...withLocale('en'),
      props: {
        sections: [{ heading: '<em>Head</em>', clauses: ['<b>clause</b>'] }],
        parties: [{ role: '<i>role</i>', name: '<u>name</u>' }],
        notes: [{ ref: '<s>ref</s>', text: '<mark>note</mark>' }],
      },
    })
    expect(container.querySelector('main em, main b, main i, main u, main s, main mark')).toBeNull()
    expect(screen.getByText('<b>clause</b>')).toBeInTheDocument()
  })

  it('wraps the legal page shell: skip link, main landmark and language switch', async () => {
    const navigate = vi.fn()
    render(GovueAgreementPage, {
      ...withLocale('de'),
      props: { sections, navigate },
    })
    expect(screen.getByRole('link', { name: 'Zum Inhalt springen' })).toHaveAttribute(
      'href',
      '#main',
    )
    expect(screen.getByRole('main')).toHaveAttribute('id', 'main')
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Sprache' }), 'en')
    expect(navigate).toHaveBeenCalledWith('/en/agreement')
  })

  it('leaves the skip link and the language switch out on request', () => {
    render(GovueAgreementPage, {
      ...withLocale('en'),
      props: { sections, skipLink: false, languageSwitch: false },
    })
    expect(screen.queryByRole('link', { name: 'Skip to content' })).toBeNull()
    expect(screen.queryByRole('combobox')).toBeNull()
  })

  it('renders in English without the language layer', () => {
    render(GovueAgreementPage, { props: { parties, sections, notes } })
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Agreement')
    expect(screen.getByRole('heading', { level: 2, name: 'Parties' })).toBeVisible()
    expect(screen.queryByRole('combobox')).toBeNull()
  })

  // The theme tokens are the only colours: the file scan of tokens.test.ts
  // fails any class that is not a declared token. This pins the markup.
  it('colours its blocks with role token classes only', () => {
    const { container } = render(GovueAgreementPage, {
      ...withLocale('en'),
      props: { parties, sections, notes },
    })
    const own = container.querySelectorAll('[data-agreement], [data-agreement] *')
    expect(own.length).toBeGreaterThan(0)
    const classes = [...own].flatMap((el) => [...el.classList])
    const colours = classes.filter((c) => /^(?:bg|text|border)-/.test(c))
    expect(colours.length).toBeGreaterThan(0)
    for (const name of colours) {
      expect(name).toMatch(
        /^(?:bg-(?:surface|bg-subtle|warning-subtle)|text-(?:text|text-muted|warning-text|xs|sm|base|xl)|border-border|border)$/,
      )
    }
    expect(classes.some((c) => c.startsWith('dark:'))).toBe(false)
  })
})
