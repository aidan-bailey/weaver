import { describe, it, expect } from 'vitest'
import { issueFormToSettings, issueSettingsError, issueSettingsToForm } from './issueSyncSettings'

describe('issueSettingsToForm and issueFormToSettings', () => {
  const settings = { enabled: true, interval_seconds: 300, anon_interval_seconds: 1800 }

  it('shows both intervals in minutes', () => {
    expect(issueSettingsToForm(settings)).toEqual({ enabled: true, interval: '5', anonInterval: '30' })
  })
  it('round-trips whole minutes', () => {
    expect(issueFormToSettings(issueSettingsToForm(settings))).toEqual(settings)
    expect(issueFormToSettings(issueSettingsToForm(settings), settings)).toEqual(settings)
  })
  it('ignores spaces around a number', () => {
    expect(issueFormToSettings({ enabled: false, interval: ' 5 ', anonInterval: '30 ' })).toEqual({
      enabled: false,
      interval_seconds: 300,
      anon_interval_seconds: 1800,
    })
  })
  it('returns null for a form with an error', () => {
    expect(issueFormToSettings({ enabled: true, interval: '', anonInterval: '30' })).toBeNull()
    expect(issueFormToSettings({ enabled: true, interval: '5', anonInterval: '1441' }, settings)).toBeNull()
  })

  describe('with the server settings as the base', () => {
    const base = { enabled: true, interval_seconds: 90, anon_interval_seconds: 1830 }

    it('keeps stored seconds that are not whole minutes while the field still shows them', () => {
      const form = { ...issueSettingsToForm(base), enabled: false }
      expect(form.interval).toBe('1.5')
      expect(issueFormToSettings(form, base)).toEqual({ ...base, enabled: false })
    })
    it('keeps them when the same number of minutes is typed again, spaces and all', () => {
      expect(issueFormToSettings({ ...issueSettingsToForm(base), interval: ' 1.5 ' }, base)?.interval_seconds).toBe(90)
    })
    it('converts a different number of minutes, leaving the other field at its stored seconds', () => {
      expect(issueFormToSettings({ ...issueSettingsToForm(base), interval: '3' }, base)).toEqual({
        enabled: true,
        interval_seconds: 180,
        anon_interval_seconds: 1830,
      })
    })
    it('stores 120 s when 2 is typed over a stored 90 s, which the field shows as 1.5', () => {
      expect(issueFormToSettings({ ...issueSettingsToForm(base), interval: '2' }, base)?.interval_seconds).toBe(120)
    })
    it('keeps 100 s while the untouched field still shows 1.67', () => {
      const hundred = { ...base, interval_seconds: 100 }
      const form = { ...issueSettingsToForm(hundred), enabled: false }
      expect(form.interval).toBe('1.67')
      expect(issueFormToSettings(form, hundred)?.interval_seconds).toBe(100)
    })
    it('converts the minutes when there is no base', () => {
      expect(issueFormToSettings(issueSettingsToForm(base))).toEqual({ enabled: true, interval_seconds: 90, anon_interval_seconds: 1830 })
    })
  })
})

describe('issueSettingsError', () => {
  const ok = { enabled: true, interval: '5', anonInterval: '30' }

  it('is null at every end of the range', () => {
    expect(issueSettingsError(ok)).toBeNull()
    expect(issueSettingsError({ ...ok, interval: '1', anonInterval: '1440' })).toBeNull()
    expect(issueSettingsError({ ...ok, interval: '1.5', anonInterval: '2.25' })).toBeNull()
    expect(issueSettingsError({ ...ok, interval: '1,5', anonInterval: '2,25' })).toBeNull()
  })
  it('names the interval field first', () => {
    expect(issueSettingsError({ ...ok, interval: '0', anonInterval: '0' })).toBe('interval')
    expect(issueSettingsError({ ...ok, interval: '1441' })).toBe('interval')
  })
  it('names the anonymous field', () => {
    expect(issueSettingsError({ ...ok, anonInterval: '' })).toBe('anonInterval')
    expect(issueSettingsError({ ...ok, anonInterval: 'abc' })).toBe('anonInterval')
  })
  it.each(['', ' ', '0', '0.99', '1441', '1.234', '-3', '5e2', 'abc', '1,234', '1.234,5', '0x10', '٥'])('refuses %j', (bad) => {
    expect(issueSettingsError({ ...ok, interval: bad })).toBe('interval')
  })
})
