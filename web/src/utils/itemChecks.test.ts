import { describe, it, expect } from 'vitest'
import en from '@/i18n/en.json'
import { PAUSED_REASONS, itemChecksBlocker, pausedReasonKey } from './itemChecks'

const enKeys = en as Record<string, string>

describe('itemChecksBlocker', () => {
  it('names semantic search first, whether or not a key is saved', () => {
    expect(itemChecksBlocker(false, false)).toBe('semantic_search')
    expect(itemChecksBlocker(false, true)).toBe('semantic_search')
  })

  it('names the model key when only it is missing', () => {
    expect(itemChecksBlocker(true, false)).toBe('model_key')
  })

  it('is null when both prerequisites are met', () => {
    expect(itemChecksBlocker(true, true)).toBeNull()
  })
})

describe('pausedReasonKey', () => {
  it('returns the reason-specific key for each known reason', () => {
    for (const reason of PAUSED_REASONS) {
      expect(pausedReasonKey(reason)).toBe(`admin.features.itemChecks.paused.${reason}`)
    }
  })

  it('lists the reasons the worker can write', () => {
    expect([...PAUSED_REASONS].sort()).toEqual(
      ['billing', 'key_rejected', 'key_unreadable', 'no_such_model', 'not_configured', 'rate_limited', 'unavailable'],
    )
  })

  it('falls back to the unavailable key for an empty or unknown reason', () => {
    expect(pausedReasonKey('')).toBe('admin.features.itemChecks.paused.unavailable')
    expect(pausedReasonKey('something_new')).toBe('admin.features.itemChecks.paused.unavailable')
  })

  it('only ever returns keys that exist in en.json', () => {
    for (const reason of [...PAUSED_REASONS, '', 'something_new']) {
      expect(enKeys[pausedReasonKey(reason)], pausedReasonKey(reason)).toBeTruthy()
    }
  })
})
