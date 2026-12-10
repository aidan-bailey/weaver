import { describe, it, expect } from 'vitest'
import { minutesFromSeconds, parseSyncMinutes } from './issueSyncSettings'

describe('minutesFromSeconds', () => {
  it('converts whole minutes', () => {
    expect(minutesFromSeconds(300)).toBe(5)
    expect(minutesFromSeconds(86400)).toBe(1440)
  })
  it('shows an interval under a minute as 1', () => expect(minutesFromSeconds(45)).toBe(1))
  it('rounds up', () => expect(minutesFromSeconds(90)).toBe(2))
  it('stays within 1 to 1440', () => {
    expect(minutesFromSeconds(0)).toBe(1)
    expect(minutesFromSeconds(999999)).toBe(1440)
  })
})

describe('parseSyncMinutes', () => {
  it.each(['1', '5', '1440', ' 30 '])('accepts %j', (ok) => expect(parseSyncMinutes(ok)).not.toBeNull())
  it('returns the number', () => expect(parseSyncMinutes('30')).toBe(30))
  it.each(['', ' ', '0', '1441', '2.5', '-3', '5e2', 'abc', '1,5', '0x10', '٥'])('refuses %j', (bad) =>
    expect(parseSyncMinutes(bad)).toBeNull())
})
