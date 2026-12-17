import { describe, it, expect } from 'vitest'
import en from '@/i18n/en.json'
import type { ItemFinding } from '@/api/itemChecks'
import {
  FINDING_KINDS,
  failedChangeFor,
  PAUSED_REASONS,
  clipPausedMessage,
  findingKindKey,
  findingStatementKeys,
  itemChecksBlocker,
  pausedReasonKey,
  problemsHeadingKey,
  splitFindings,
} from './itemChecks'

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

function finding(id: string, dismissedAt: string | null): ItemFinding {
  return {
    id,
    kind: 'conflict',
    confidence: 'high',
    explanation: '',
    statement: '',
    other_statement: '',
    other: { display_id: 'P-1', project_key: 'P', item_number: 1, title: 't', status: 'open', status_category: 'todo' },
    dismissed_at: dismissedAt,
    dismissed_by: null,
    created_at: '2026-12-14T00:00:00Z',
    updated_at: '2026-12-14T00:00:00Z',
  }
}

describe('splitFindings', () => {
  it('splits on dismissed_at and keeps each side in the order given', () => {
    const list = [
      finding('a', null),
      finding('b', '2026-12-14T01:00:00Z'),
      finding('c', null),
      finding('d', '2026-12-14T02:00:00Z'),
      finding('e', null),
    ]
    const { open, dismissed } = splitFindings(list)
    expect(open.map((f) => f.id)).toEqual(['a', 'c', 'e'])
    expect(dismissed.map((f) => f.id)).toEqual(['b', 'd'])
  })

  it('returns two empty lists for none', () => {
    expect(splitFindings([])).toEqual({ open: [], dismissed: [] })
  })
})

describe('findingKindKey', () => {
  it('lists the five kinds', () => {
    expect([...FINDING_KINDS]).toEqual(['duplicate', 'overlap', 'conflict', 'stale', 'self_stale'])
  })

  it('names a key for each kind that exists in en.json', () => {
    for (const kind of FINDING_KINDS) {
      expect(findingKindKey(kind)).toBe(`itemChecks.problems.kind.${kind}`)
      expect(enKeys[findingKindKey(kind)], kind).toBeTruthy()
    }
  })
})

describe('findingStatementKeys', () => {
  it('labels a self-stale finding by description and comments', () => {
    expect(findingStatementKeys('self_stale')).toEqual(['itemChecks.problems.description', 'itemChecks.problems.comments'])
  })

  it('labels every other kind here and there', () => {
    for (const kind of FINDING_KINDS.filter((k) => k !== 'self_stale')) {
      expect(findingStatementKeys(kind), kind).toEqual(['itemChecks.problems.here', 'itemChecks.problems.there'])
    }
  })

  it('only returns keys that exist in en.json', () => {
    for (const kind of FINDING_KINDS) {
      for (const key of findingStatementKeys(kind)) expect(enKeys[key], key).toBeTruthy()
    }
  })
})

describe('problemsHeadingKey', () => {
  it('counts the open problems while there are any', () => {
    expect(problemsHeadingKey(2, 0)).toBe('itemChecks.problems.title')
    expect(problemsHeadingKey(1, 3)).toBe('itemChecks.problems.title')
  })

  it('reads "No open problems" when only dismissed ones are left', () => {
    expect(problemsHeadingKey(0, 1)).toBe('itemChecks.problems.noneOpen')
  })

  it('keeps the counted heading with no findings at all, as a failed load shows it', () => {
    expect(problemsHeadingKey(0, 0)).toBe('itemChecks.problems.title')
  })

  it('names keys that exist in en.json', () => {
    expect(enKeys[problemsHeadingKey(0, 1)]).toBe('No open problems')
    expect(enKeys[problemsHeadingKey(1, 0)]).toContain('{{n}}')
  })
})

describe('failedChangeFor', () => {
  const failure = { findingId: 'a', error: new Error('boom'), updatedAt: 100 }

  it('shows a failure under the finding it names while the findings are the ones it saw', () => {
    expect(failedChangeFor(failure, 'a', 100)).toBe(failure)
  })

  it('shows nothing under another finding', () => {
    expect(failedChangeFor(failure, 'b', 100)).toBeNull()
  })

  it('shows nothing once the findings were refetched', () => {
    expect(failedChangeFor(failure, 'a', 101)).toBeNull()
  })

  it('shows nothing without a failure', () => {
    expect(failedChangeFor(null, 'a', 100)).toBeNull()
  })

  it('keeps a failure whose error is not truthy', () => {
    const empty = { findingId: 'a', error: undefined, updatedAt: 5 }
    expect(failedChangeFor(empty, 'a', 5)).toBe(empty)
  })
})
