import { describe, it, expect } from 'vitest'
import type { Ask } from '@/api/loomTypes'
import {
  MAX_MESSAGE_BYTES,
  allowBody,
  answerBody,
  emptyDraft,
  isPlanApproval,
  pickOption,
  setOther,
  suggestionPersists,
  tooLong,
  utf8Length,
  type QuestionDraft,
} from './loomAsks'

const ask: Ask = {
  id: 'a1', kind: 'question', agent: '', opened: '', answering: false,
  questions: [
    { question: 'Which DB?', header: 'DB', multi: false, options: [{ label: 'pg', description: '' }, { label: 'sqlite', description: '' }] },
    { question: 'Which features?', header: 'F', multi: true, options: [{ label: 'a', description: '' }, { label: 'b', description: '' }] },
  ],
  suggestions: [{ label: 'Always allow ls' }, { label: 'Allow ls in this repo', persists: true }],
}

describe('utf8Length', () => {
  it('counts UTF-8 bytes, not UTF-16 units', () => {
    expect(utf8Length('abc')).toBe(3)
    expect(utf8Length('é')).toBe(2)
    expect(utf8Length('😀')).toBe(4)
  })
})

describe('pickOption and setOther', () => {
  it('keeps one label on a single-select question and clears Other', () => {
    let a: QuestionDraft = { labels: [], other: 'x', note: '' }
    a = pickOption(a, 'pg', false)
    expect(a).toEqual({ labels: ['pg'], other: '', note: '' })
    expect(pickOption(a, 'sqlite', false).labels).toEqual(['sqlite'])
  })
  it('toggles labels on a multi-select question', () => {
    let a: QuestionDraft = { labels: [], other: '', note: '' }
    a = pickOption(a, 'a', true)
    a = pickOption(a, 'b', true)
    expect(a.labels).toEqual(['a', 'b'])
    expect(pickOption(a, 'a', true).labels).toEqual(['b'])
  })
  it('drops a single-select label when Other is typed', () => {
    expect(setOther({ labels: ['pg'], other: '', note: '' }, 'mysql', false)).toEqual({ labels: [], other: 'mysql', note: '' })
    expect(setOther({ labels: ['a'], other: '', note: '' }, 'c', true).labels).toEqual(['a'])
  })
})

describe('answerBody', () => {
  it('is null until every question is answered', () => {
    const d = emptyDraft(ask)
    expect(answerBody(ask, d)).toBeNull()
    d.answers['Which DB?'] = { labels: ['pg'], other: '', note: '' }
    expect(answerBody(ask, d)).toBeNull()
  })
  it('builds the body, trimming and leaving out empty texts', () => {
    const d = emptyDraft(ask)
    d.answers['Which DB?'] = { labels: ['pg'], other: '', note: '  fast  ' }
    d.answers['Which features?'] = { labels: [], other: ' c ', note: '' }
    expect(answerBody(ask, d)).toEqual({
      answers: { 'Which DB?': { labels: ['pg'], note: 'fast' }, 'Which features?': { labels: [], other: 'c' } },
    })
  })
  it('sends a single-select question its last label, never Other too', () => {
    const d = emptyDraft(ask)
    d.answers['Which DB?'] = { labels: ['sqlite', 'pg'], other: 'ignored', note: '' }
    d.answers['Which features?'] = { labels: ['a'], other: '', note: '' }
    expect(answerBody(ask, d)?.answers?.['Which DB?']).toEqual({ labels: ['pg'] })
  })
  it('is null when a sent text is over the limit, and tooLong says so', () => {
    const d = emptyDraft(ask)
    d.answers['Which DB?'] = { labels: ['pg'], other: '', note: 'x'.repeat(MAX_MESSAGE_BYTES + 1) }
    d.answers['Which features?'] = { labels: ['a'], other: '', note: '' }
    expect(answerBody(ask, d)).toBeNull()
    expect(tooLong(d)).toBe(true)
    expect(tooLong(emptyDraft(ask))).toBe(false)
  })
  it('is null for an ask without questions', () => {
    expect(answerBody({ ...ask, questions: [] }, emptyDraft(ask))).toBeNull()
  })
})

describe('allowBody and suggestionPersists', () => {
  it('builds the plain and the suggested Allow', () => {
    expect(allowBody(ask, 0)).toEqual({ allow: true })
    expect(allowBody(ask, 2)).toEqual({ allow: true, suggestion: 2 })
  })
  it('refuses a suggestion the ask does not hold', () => {
    expect(() => allowBody(ask, 3)).toThrow()
  })
  it('says which suggestions Claude would save', () => {
    expect(suggestionPersists(ask, 0)).toBe(false)
    expect(suggestionPersists(ask, 1)).toBe(false)
    expect(suggestionPersists(ask, 2)).toBe(true)
  })
})

describe('isPlanApproval', () => {
  it('is true for an ExitPlanMode permission ask only', () => {
    expect(isPlanApproval({ ...ask, kind: 'permission', tool: 'ExitPlanMode' })).toBe(true)
    expect(isPlanApproval({ ...ask, kind: 'permission', tool: 'Bash' })).toBe(false)
    expect(isPlanApproval({ ...ask, kind: 'question' })).toBe(false)
  })
})
