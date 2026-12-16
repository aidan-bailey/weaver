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

describe('relativeTime at a unit\'s edge', () => {
  const at = Date.parse('2026-12-11T10:00:00Z')

  it('steps up a unit when the rounded value reaches the next unit', () => {
    expect(relativeTime('2026-12-11T09:59:00.400Z', at, 'en')).toBe('1 minute ago')
    expect(relativeTime('2026-12-11T09:00:24Z', at, 'en')).toBe('1 hour ago')
    expect(relativeTime('2026-12-10T10:06:00Z', at, 'en')).toBe('yesterday')
    expect(relativeTime('2026-11-11T19:36:00Z', at, 'en')).toBe('last month')
    expect(relativeTime('2025-12-26T10:00:00Z', at, 'en')).toBe('last year')
    expect(relativeTime('2026-12-11T11:59:40Z', at, 'en')).toBe('in 2 hours')
  })

  it('keeps the unit just below the edge', () => {
    expect(relativeTime('2026-12-11T09:00:36Z', at, 'en')).toBe('59 minutes ago')
    expect(relativeTime('2026-12-10T10:40:00Z', at, 'en')).toBe('23 hours ago')
    expect(relativeTime('2026-01-10T10:00:00Z', at, 'en')).toBe('11 months ago')
  })
})

describe('localDate', () => {
  it('shows a due date as its own calendar day', () => {
    expect(localDate('2026-12-11', 'en')).toBe('Dec 11, 2026')
    expect(localDate('2026-13', 'en')).toBe('')
  })

  it('refuses a well-formed date that is no real day', () => {
    expect(localDate('2026-02-31', 'en')).toBe('')
    expect(localDate('2026-13-01', 'en')).toBe('')
    expect(localDate('2026-00-10', 'en')).toBe('')
    expect(localDate('2028-02-29', 'en')).toBe('Feb 29, 2028')
  })
})
