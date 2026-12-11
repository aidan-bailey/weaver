import { describe, expect, it } from 'vitest'
import { localDate, relativeTime } from './relativeTime'

const now = Date.parse('2026-12-11T10:00:00Z')

describe('relativeTime', () => {
  it('words a time in the past and the future, in the given language', () => {
    expect(relativeTime('2026-12-11T09:55:00Z', now, 'en')).toBe('5 minutes ago')
    expect(relativeTime('2026-12-11T09:59:40Z', now, 'en')).toBe('20 seconds ago')
    expect(relativeTime('2026-12-10T10:00:00Z', now, 'en')).toBe('yesterday')
    expect(relativeTime('2026-12-14T10:00:00Z', now, 'en')).toBe('in 3 days')
    expect(relativeTime('2026-12-11T09:55:00Z', now, 'de')).toBe('vor 5 Minuten')
    expect(relativeTime('nonsense', now, 'en')).toBe('')
  })

  it('picks the unit by the size of the difference', () => {
    expect(relativeTime('2026-12-11T07:00:00Z', now, 'en')).toBe('3 hours ago')
    expect(relativeTime('2026-11-11T10:00:00Z', now, 'en')).toBe('last month')
    expect(relativeTime('2025-12-11T10:00:00Z', now, 'en')).toBe('last year')
  })
})

describe('localDate', () => {
  it('shows a due date as its own calendar day', () => {
    expect(localDate('2026-12-11', 'en')).toBe('Dec 11, 2026')
    expect(localDate('2026-13', 'en')).toBe('')
  })
})
