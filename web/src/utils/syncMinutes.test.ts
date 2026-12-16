import { describe, it, expect } from 'vitest'
import { formatSyncMinutes, SYNC_MINUTES_RANGE, syncMinutesToSeconds } from './syncMinutes'

describe('formatSyncMinutes', () => {
  it.each([
    [60, '1'],
    [120, '2'],
    [1800, '30'],
    [86400, '1440'],
    [90, '1.5'],
    [100, '1.67'],
    [75, '1.25'],
    [61, '1.02'],
  ])('shows %i s as %j', (seconds, text) => expect(formatSyncMinutes(seconds)).toBe(text))
  it('trims trailing zeros', () => expect(formatSyncMinutes(66)).toBe('1.1'))
  it('shows text that converts back to the same seconds, for every second of the range', () => {
    for (let s = 60; s <= 86400; s++) expect(syncMinutesToSeconds(formatSyncMinutes(s), SYNC_MINUTES_RANGE)).toBe(s)
  })
})

describe('syncMinutesToSeconds', () => {
  it.each([
    ['2', 120],
    [' 30 ', 1800],
    ['1.5', 90],
    ['1.67', 100],
    ['1.01', 61],
    ['1.23', 74],
    ['1,5', 90],
    [' 1,67 ', 100],
    ['2,0', 120],
  ])('converts %j', (text, seconds) => expect(syncMinutesToSeconds(text, SYNC_MINUTES_RANGE)).toBe(seconds))
  it('accepts both ends of the range', () => {
    expect(syncMinutesToSeconds('1', SYNC_MINUTES_RANGE)).toBe(60)
    expect(syncMinutesToSeconds('1440', SYNC_MINUTES_RANGE)).toBe(86400)
  })
  it.each(['', ' ', '0', '0.5', '0.99', '1441', '1440.01', '-3', '5e2', 'abc', '.5', ',5', '1,', '1,234', '1.234,5', '1,234.5', '1,234,5', '1,5,2', '1,5.2', '1 ,5', '1.', '1.234', '1.5.2', '0x10', '٥'])(
    'refuses %j',
    (bad) => expect(syncMinutesToSeconds(bad, SYNC_MINUTES_RANGE)).toBeNull(),
  )

  describe('with the stored seconds', () => {
    it('shows a stored 90 s as 1.5, and typing 2 stores 120', () => {
      expect(formatSyncMinutes(90)).toBe('1.5')
      expect(syncMinutesToSeconds('2', SYNC_MINUTES_RANGE, 90)).toBe(120)
    })
    it('keeps the stored seconds while the shown text is unchanged', () => {
      expect(syncMinutesToSeconds('1.67', SYNC_MINUTES_RANGE, 100)).toBe(100)
      expect(syncMinutesToSeconds(' 1.5 ', SYNC_MINUTES_RANGE, 90)).toBe(90)
      expect(syncMinutesToSeconds('1.50', SYNC_MINUTES_RANGE, 90)).toBe(90)
      expect(syncMinutesToSeconds('2', SYNC_MINUTES_RANGE, 120)).toBe(120)
    })
    it('reads a decimal comma like a dot, so 1,5 over a stored 90 s is unchanged', () => {
      expect(syncMinutesToSeconds('1,5', SYNC_MINUTES_RANGE, 90)).toBe(90)
      expect(syncMinutesToSeconds('1,67', SYNC_MINUTES_RANGE, 100)).toBe(100)
      expect(syncMinutesToSeconds('1,6', SYNC_MINUTES_RANGE, 100)).toBe(96)
    })
    it('converts any other text, and still refuses a bad one', () => {
      expect(syncMinutesToSeconds('1.6', SYNC_MINUTES_RANGE, 100)).toBe(96)
      expect(syncMinutesToSeconds('0', SYNC_MINUTES_RANGE, 90)).toBeNull()
      expect(syncMinutesToSeconds('abc', SYNC_MINUTES_RANGE, 90)).toBeNull()
    })
  })
})
