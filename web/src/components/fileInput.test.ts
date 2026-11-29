// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest'

import { acceptLabels, formatBytes, matchesAccept } from './fileInput'

const png = { name: 'Lamp.PNG', type: 'image/png' }

describe('matchesAccept', () => {
  it('accepts everything without a list', () => {
    expect(matchesAccept(png)).toBe(true)
    expect(matchesAccept(png, '')).toBe(true)
    expect(matchesAccept(png, ' , ')).toBe(true)
  })

  it('matches an exact type', () => {
    expect(matchesAccept(png, 'image/png')).toBe(true)
    expect(matchesAccept(png, 'image/jpeg')).toBe(false)
    expect(matchesAccept(png, 'image/jpeg, image/PNG')).toBe(true)
  })

  it('matches a family', () => {
    expect(matchesAccept(png, 'image/*')).toBe(true)
    expect(matchesAccept(png, 'video/*')).toBe(false)
  })

  it('matches an extension without regard to case', () => {
    expect(matchesAccept(png, '.png')).toBe(true)
    expect(matchesAccept(png, '.pdf')).toBe(false)
  })

  it('falls back to the extension when the browser names no type', () => {
    const unnamed = { name: 'lamp.png', type: '' }
    expect(matchesAccept(unnamed, '.png')).toBe(true)
    expect(matchesAccept(unnamed, 'image/png')).toBe(false)
  })

  it('does not take a type for an extension', () => {
    expect(matchesAccept({ name: 'lamp', type: 'image/png' }, '.png')).toBe(false)
  })
})

describe('acceptLabels', () => {
  it('names a type, an extension and a family', () => {
    expect(acceptLabels('image/png, .pdf, video/*')).toEqual(['PNG', 'PDF', 'video'])
  })

  it('reads a structured suffix as its first part and drops duplicates', () => {
    expect(acceptLabels('image/svg+xml,.svg,image/png,.PNG')).toEqual(['SVG', 'PNG'])
  })

  it('has none without a list', () => {
    expect(acceptLabels(undefined)).toEqual([])
  })
})

describe('formatBytes', () => {
  it('steps in 1024 and keeps one decimal at most', () => {
    expect(formatBytes(0)).toBe('0 B')
    expect(formatBytes(1023)).toBe('1,023 B')
    expect(formatBytes(1024)).toBe('1 KB')
    expect(formatBytes(1536)).toBe('1.5 KB')
    expect(formatBytes(5 * 1024 * 1024)).toBe('5 MB')
    expect(formatBytes(3 * 1024 ** 3)).toBe('3 GB')
  })

  it('stops at gigabytes', () => {
    expect(formatBytes(2048 * 1024 ** 3)).toBe('2,048 GB')
  })

  it('writes the number the way the locale does', () => {
    expect(formatBytes(1536, 'de')).toBe('1,5 KB')
  })

  it('never goes below zero', () => {
    expect(formatBytes(-5)).toBe('0 B')
  })
})
