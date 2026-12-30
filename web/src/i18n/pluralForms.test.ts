import { createInstance } from 'i18next'
import { describe, expect, it } from 'vitest'
import ar from './ar.json'
import en from './en.json'
import { withPluralForms } from './pluralForms'

describe('withPluralForms', () => {
  it('fills the forms a language uses from _other and keeps the ones it has', () => {
    expect(withPluralForms('ar', { a_one: 'one', a_two: 'two', a_other: 'other', b: 'plain' })).toEqual({
      a_zero: 'other', a_one: 'one', a_two: 'two', a_few: 'other', a_many: 'other', a_other: 'other', b: 'plain',
    })
  })

  it('leaves no count in English on an Arabic page', async () => {
    const i18n = createInstance()
    await i18n.init({
      lng: 'ar',
      fallbackLng: 'en',
      resources: { en: { translation: en }, ar: { translation: withPluralForms('ar', ar) } },
      interpolation: { escapeValue: false },
    })
    const counted = Object.keys(ar).filter((key) => key.endsWith('_other')).map((key) => key.slice(0, -'_other'.length))
    expect(counted.length).toBeGreaterThan(0)
    for (const key of counted) {
      for (const count of [0, 2, 5, 11, 100]) {
        expect(i18n.t(key, { count }), `${key} for ${count}`).toBe(i18n.t(`${key}_other`, { lng: 'ar', replace: { count } }))
      }
    }
  })
})
