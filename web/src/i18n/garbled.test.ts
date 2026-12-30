import { describe, it, expect } from 'vitest'
import en from './en.json'
import ar from './ar.json'
import de from './de.json'
import es from './es.json'
import fr from './fr.json'
import ja from './ja.json'
import ko from './ko.json'
import pt from './pt.json'
import zh from './zh.json'

const locales: Record<string, Record<string, string>> = { en, ar, de, es, fr, ja, ko, pt, zh }

describe('locale files', () => {
  // A letter whose bytes were cut apart is saved as U+FFFD and drawn as a question mark in a diamond.
  it.each(Object.keys(locales))('%s has no broken letters', (locale) => {
    const broken = Object.keys(locales[locale]).filter((key) => locales[locale][key].includes('\uFFFD'))
    expect(broken).toEqual([])
  })
})
