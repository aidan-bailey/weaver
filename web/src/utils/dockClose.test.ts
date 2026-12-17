import i18next from 'i18next'
import { describe, expect, it } from 'vitest'
import ar from '@/i18n/ar.json'
import de from '@/i18n/de.json'
import en from '@/i18n/en.json'
import es from '@/i18n/es.json'
import fr from '@/i18n/fr.json'
import ja from '@/i18n/ja.json'
import ko from '@/i18n/ko.json'
import pt from '@/i18n/pt.json'
import zh from '@/i18n/zh.json'
import { busyAgentNames, closeBusyCopy } from './dockClose'

describe('closeBusyCopy', () => {
  it('names the agent when one chat is busy', () => {
    expect(closeBusyCopy(['Reader'])).toEqual({ key: 'assistant.closeBusyConfirm', params: { name: 'Reader' } })
  })

  it('counts the chats when several are busy', () => {
    expect(closeBusyCopy(['Assistant', 'Reader'])).toEqual({ key: 'assistant.closeBusyConfirmMany', params: { count: 2 } })
    expect(closeBusyCopy(['A', 'B', 'C']).params).toEqual({ count: 3 })
  })

  it('counts two chats of the same agent as two', () => {
    expect(closeBusyCopy(['Reader', 'Reader']).params).toEqual({ count: 2 })
  })
})

describe('busyAgentNames', () => {
  it('names the built-in Assistant by the translated title and a custom agent by its own name', () => {
    const busy = [
      { agent: { key: 'assistant', name: 'Assistant' } },
      { agent: { key: 'reader', name: 'Reader' } },
    ]
    expect(busyAgentNames(busy, 'Der Assistent')).toEqual(['Der Assistent', 'Reader'])
  })

  it('keeps a name an admin gave the Assistant', () => {
    expect(busyAgentNames([{ agent: { key: 'assistant', name: 'Helper' } }], 'Der Assistent')).toEqual(['Helper'])
  })
})

// The several-chats text is one plain key: a locale with plural forms its file doesn't hold (Arabic has more
// than `_one`/`_other`) would otherwise fall back to English for the counts it has no form for.
describe('the busy-close text through i18next', () => {
  const locales: Record<string, Record<string, string>> = { en, ar, de, es, fr, ja, ko, pt, zh }
  const counts = [2, 3, 10, 11, 100]

  for (const [lng, strings] of Object.entries(locales)) {
    it(`reads ${lng}'s own text for every count of two or more`, async () => {
      const i18n = i18next.createInstance()
      await i18n.init({
        lng,
        fallbackLng: 'en',
        resources: { en: { translation: en }, [lng]: { translation: strings } },
        interpolation: { escapeValue: false },
      })
      for (const count of counts) {
        const { key, params } = closeBusyCopy(Array.from({ length: count }, () => 'Reader'))
        expect(i18n.t(key, params)).toBe(strings[key].replace('{{count}}', String(count)))
      }
    })
  }
})
