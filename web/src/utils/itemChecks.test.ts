import { describe, it, expect } from 'vitest'
import en from '@/i18n/en.json'
import { PAUSED_REASONS, clipPausedMessage, itemChecksBlocker, pausedReasonKey } from './itemChecks'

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

describe('clipPausedMessage', () => {
  it('leaves a short message unchanged', () => {
    expect(clipPausedMessage('The provider rejected the key.')).toBe('The provider rejected the key.')
  })

  it('returns an empty message as empty, whitespace included', () => {
    expect(clipPausedMessage('')).toBe('')
    expect(clipPausedMessage('  \n ')).toBe('')
  })

  it('trims the message it keeps', () => {
    expect(clipPausedMessage('  rate limited \n')).toBe('rate limited')
  })

  it('keeps a message of exactly 300 characters whole', () => {
    const exact = 'a'.repeat(300)
    expect(clipPausedMessage(exact)).toBe(exact)
  })

  it('cuts a message of 301 characters to 300 and adds the ellipsis', () => {
    const clipped = clipPausedMessage('a'.repeat(301))
    expect(clipped).toBe(`${'a'.repeat(300)}…`)
  })

  it('cuts a long message at 300 characters, dropping trailing spaces before the ellipsis', () => {
    const clipped = clipPausedMessage(`${'a'.repeat(295)}     tail that is cut off`)
    expect(clipped).toBe(`${'a'.repeat(295)}…`)
  })

  it('counts a character outside the BMP once and never splits it', () => {
    const clipped = clipPausedMessage('😀'.repeat(301))
    expect(clipped).toBe(`${'😀'.repeat(300)}…`)
    expect(Array.from(clipped)).toHaveLength(301)
  })
})
