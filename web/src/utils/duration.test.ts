import i18next from 'i18next'
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { formatRelativeTime } from './duration'

const NOW = Date.parse('2026-12-11T10:00:00Z')
const MINUTE = 60_000
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR
const ago = (ms: number) => formatRelativeTime(new Date(NOW - ms))

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(NOW)
})
afterEach(() => {
  vi.useRealTimers()
})

describe('formatRelativeTime before i18next has a language', () => {
  it('is English', () => {
    expect(i18next.resolvedLanguage).toBeUndefined()
    expect(ago(3 * HOUR)).toBe('3h ago')
  })
})

describe('formatRelativeTime', () => {
  beforeAll(async () => {
    const texts = { translation: { ready: 'yes' } }
    await i18next.init({ lng: 'en', fallbackLng: 'en', resources: { en: texts, de: texts, es: texts, ja: texts, ar: texts } })
  })
  const setLanguage = (language: string) => i18next.changeLanguage(language)

  it('keeps the short English form at every unit', async () => {
    await setLanguage('en')
    expect(ago(0)).toBe('< 1m ago')
    expect(ago(59_999)).toBe('< 1m ago')
    expect(ago(-5 * MINUTE)).toBe('< 1m ago')
    expect(ago(MINUTE)).toBe('1m ago')
    expect(ago(59 * MINUTE)).toBe('59m ago')
    expect(ago(HOUR)).toBe('1h ago')
    expect(ago(5 * DAY)).toBe('5d ago')
    expect(ago(14 * DAY)).toBe('2w ago')
    expect(ago(90 * DAY)).toBe('3mo ago')
    expect(formatRelativeTime('2026-12-11T07:00:00Z')).toBe('3h ago')
  })

  it('words the time in the UI\'s language', async () => {
    await setLanguage('de')
    expect(ago(30_000)).toBe('vor < 1 Min.')
    expect(ago(21 * MINUTE)).toBe('vor 21 Min.')
    expect(ago(3 * HOUR)).toBe('vor 3 Std.')
    expect(ago(14 * DAY)).toBe('vor 2 Wochen')
    await setLanguage('ja')
    expect(ago(30_000)).toMatch(/^< 1\s?分前$/)
  })

  it('uses the language the texts are in: a regional one resolves to its base, an unknown one to English', async () => {
    await setLanguage('de-AT')
    expect(ago(3 * HOUR)).toBe('vor 3 Std.')
    await setLanguage('nl')
    expect(ago(3 * HOUR)).toBe('3h ago')
  })

  it('spells months out, which abbreviated are minutes in Spanish and the future in Arabic', async () => {
    await setLanguage('es')
    expect(ago(90 * DAY)).toBe('hace 3 meses')
    await setLanguage('ar')
    expect(ago(90 * DAY)).toBe(new Intl.RelativeTimeFormat('ar').format(-3, 'month'))
    expect(ago(90 * DAY)).not.toBe(new Intl.RelativeTimeFormat('ar').format(3, 'month'))
  })

  it('answers an unreadable date with nothing, in any language', async () => {
    for (const language of ['en', 'de']) {
      await setLanguage(language)
      expect(formatRelativeTime('nonsense')).toBe('')
    }
  })
})
