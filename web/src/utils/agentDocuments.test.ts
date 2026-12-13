import { describe, it, expect } from 'vitest'
import type { FlowSummary, Session } from '@/api/loomTypes'
import { agentSessionQueryKey } from './agentSession'
import {
  agentDocumentKindKey,
  agentDocumentQueryKey,
  documentLabel,
  documentsOfKind,
  fileName,
  sameDocumentKey,
  sessionDocuments,
  storedDocumentQueryKey,
  type SessionDocument,
} from './agentDocuments'

const SPEC = 'docs/superpowers/specs/a-design.md'
const PLAN = 'docs/superpowers/plans/a.md'

const flow = (over: Partial<FlowSummary>): FlowSummary => ({
  plan: '', spec: '', title: '', part: '', stage: '', status: '', kind: '', run: '', done: 0, total: 0,
  drafted: 0, asks: '', phase: '', updated: '', unreadable: '', spent: null, replying: false, pipeline: null,
  ...over,
})

const loom = (flows: FlowSummary[] | null): Session => ({
  id: 7, title: 't', branch: 'b', group: 'working', status: 'Running', since: '',
  wait: { reason: '', detail: '' }, last_message: '', remote_url: '', asks: null, jobs: null, flows,
})

describe('sessionDocuments', () => {
  it('reads a spec in the design stage as one design', () => {
    expect(sessionDocuments(loom([flow({ plan: SPEC, spec: SPEC, title: 'A', stage: 'design', updated: 't1' })]))).toEqual([
      { kind: 'design', path: SPEC, title: 'A', updated: 't1', flowPlan: SPEC, doc: 'spec' },
    ])
  })

  it('reads a plan with its spec as a design and a plan, both read through the plan', () => {
    expect(sessionDocuments(loom([flow({ plan: PLAN, spec: SPEC, title: 'A', stage: 'draft', updated: 't2' })]))).toEqual([
      { kind: 'design', path: SPEC, title: 'A', updated: 't2', flowPlan: PLAN, doc: 'spec' },
      { kind: 'plan', path: PLAN, title: 'A', updated: 't2', flowPlan: PLAN, doc: 'plan' },
    ])
  })

  it('reads a plan without a spec as a plan alone', () => {
    expect(sessionDocuments(loom([flow({ plan: PLAN, title: 'A', stage: 'run', updated: 't3' })]))).toEqual([
      { kind: 'plan', path: PLAN, title: 'A', updated: 't3', flowPlan: PLAN, doc: 'plan' },
    ])
  })

  it('counts a spec shared by two flows once, from the first', () => {
    const other = 'docs/superpowers/plans/b.md'
    const docs = sessionDocuments(loom([
      flow({ plan: PLAN, spec: SPEC, title: 'A', stage: 'draft', updated: 't1' }),
      flow({ plan: other, spec: SPEC, title: 'B', stage: 'draft', updated: 't2' }),
    ]))
    expect(docs.map((d) => [d.kind, d.path, d.title])).toEqual([
      ['design', SPEC, 'A'],
      ['plan', PLAN, 'A'],
      ['plan', other, 'B'],
    ])
  })

  it('skips an unreadable flow', () => {
    expect(sessionDocuments(loom([flow({ plan: PLAN, spec: SPEC, stage: 'draft', unreadable: 'parse error' })]))).toEqual([])
  })

  it('reads a flow whose unreadable field is missing', () => {
    const f = flow({ plan: PLAN, stage: 'draft' }) as Partial<FlowSummary>
    delete f.unreadable
    expect(sessionDocuments(loom([f as FlowSummary])).map((d) => d.path)).toEqual([PLAN])
  })

  it('gives no plan in the design stage even when the flow has one', () => {
    expect(sessionDocuments(loom([flow({ plan: PLAN, spec: SPEC, stage: 'design' })])).map((d) => d.kind)).toEqual(['design'])
  })

  it('uses empty strings for a missing title or updated stamp', () => {
    const f = flow({ plan: PLAN, stage: 'draft' }) as Partial<FlowSummary>
    delete f.title
    delete f.updated
    expect(sessionDocuments(loom([f as FlowSummary]))).toEqual([
      { kind: 'plan', path: PLAN, title: '', updated: '', flowPlan: PLAN, doc: 'plan' },
    ])
  })

  it('is empty for null, undefined, flows null, and flows that are not a list', () => {
    expect(sessionDocuments(null)).toEqual([])
    expect(sessionDocuments(undefined)).toEqual([])
    expect(sessionDocuments(loom(null))).toEqual([])
    expect(sessionDocuments({ ...loom(null), flows: 'soon' as unknown as FlowSummary[] })).toEqual([])
    expect(sessionDocuments({ ...loom(null), flows: [null, 7, {}] as unknown as FlowSummary[] })).toEqual([])
  })

  it('skips an entry that is not an object and reads the rest', () => {
    const flows = [null, 7, flow({ plan: PLAN, stage: 'draft' })] as unknown as FlowSummary[]
    expect(sessionDocuments(loom(flows)).map((d) => d.path)).toEqual([PLAN])
  })

  it('skips a bad entry between two good ones and reads both good ones', () => {
    const other = 'docs/superpowers/plans/b.md'
    const flows = [
      flow({ plan: PLAN, stage: 'run' }),
      null,
      'soon',
      ['x'],
      { plan: 5, spec: 7, stage: 3, title: {}, updated: [] },
      flow({ plan: other, stage: 'run' }),
    ] as unknown as FlowSummary[]
    expect(sessionDocuments(loom(flows)).map((d) => d.path)).toEqual([PLAN, other])
  })
})

describe('documentsOfKind', () => {
  const doc = (kind: SessionDocument['kind'], path: string, updated: string): SessionDocument => ({
    kind, path, title: '', updated, flowPlan: path, doc: kind === 'design' ? 'spec' : 'plan',
  })

  it('orders by updated, newest first, then by path', () => {
    const docs = [doc('plan', 'b.md', 't1'), doc('design', 'd.md', 't9'), doc('plan', 'a.md', 't1'), doc('plan', 'c.md', 't2')]
    expect(documentsOfKind(docs, 'plan').map((d) => d.path)).toEqual(['c.md', 'a.md', 'b.md'])
    expect(documentsOfKind([...docs].reverse(), 'plan').map((d) => d.path)).toEqual(['c.md', 'a.md', 'b.md'])
  })

  it('keeps only the kind and leaves its input alone', () => {
    const docs = [doc('plan', 'b.md', 't1'), doc('design', 'd.md', 't9'), doc('plan', 'a.md', 't1')]
    expect(documentsOfKind(docs, 'design').map((d) => d.path)).toEqual(['d.md'])
    expect(docs.map((d) => d.path)).toEqual(['b.md', 'd.md', 'a.md'])
  })
})

describe('agentDocumentQueryKey', () => {
  const doc = { kind: 'design', path: 'docs/a b/é#1%-design.md', title: '', updated: 't1', flowPlan: 'p', doc: 'spec' } as const

  it('is rooted outside the projects and the session keys', () => {
    const key = agentDocumentQueryKey('ADEVT', 690, doc)
    expect(key).toEqual(['agent-document', 'ADEVT', 690, 'design', 'docs/a b/é#1%-design.md', 't1'])
    expect(key[0]).not.toBe('projects')
    const session = agentSessionQueryKey('ADEVT', 690)
    expect(key.slice(0, session.length)).not.toEqual(session)
  })

  it('starts with its kind key', () => {
    const key = agentDocumentQueryKey('ADEVT', 690, doc)
    expect(key.slice(0, 4)).toEqual(agentDocumentKindKey('ADEVT', 690, 'design'))
    expect(agentDocumentKindKey('ADEVT', 690, 'design')).toEqual(['agent-document', 'ADEVT', 690, 'design'])
  })

  it('is namespaced like the other keys', () => {
    const key = agentDocumentQueryKey('ADEVT', 690, doc)
    expect(agentDocumentQueryKey('ADEVT', 690, doc, 'acme')).toEqual(['namespaces', 'acme', ...key])
    expect(agentDocumentKindKey('ADEVT', 690, 'plan', 'acme')).toEqual(['namespaces', 'acme', 'agent-document', 'ADEVT', 690, 'plan'])
  })

  it('differs for every updated stamp and path', () => {
    const key = agentDocumentQueryKey('ADEVT', 690, doc)
    expect(agentDocumentQueryKey('ADEVT', 690, { ...doc, updated: 't2' })).not.toEqual(key)
    expect(agentDocumentQueryKey('ADEVT', 690, { ...doc, path: 'other.md' })).not.toEqual(key)
    expect(agentDocumentQueryKey('ADEVT', 691, doc)).not.toEqual(key)
    expect(agentDocumentQueryKey('ADEVT', 690, { ...doc, kind: 'plan' })).not.toEqual(key)
  })
})

describe('storedDocumentQueryKey', () => {
  it('is rooted at agent-stored-document', () => {
    expect(storedDocumentQueryKey('d1', 'u1')).toEqual(['agent-stored-document', 'd1', 'u1'])
  })

  it('is namespaced like the other keys', () => {
    expect(storedDocumentQueryKey('d1', 'u1', 'acme')).toEqual(['namespaces', 'acme', 'agent-stored-document', 'd1', 'u1'])
  })
})

describe('fileName', () => {
  it('is the last segment', () => {
    expect(fileName('docs/superpowers/specs/a-design.md')).toBe('a-design.md')
    expect(fileName('a.md')).toBe('a.md')
  })
})

describe('documentLabel', () => {
  it('is the file name while no other path shares it', () => {
    const paths = ['docs/a/one.md', 'docs/b/two.md']
    expect(documentLabel('docs/a/one.md', paths)).toBe('one.md')
    expect(documentLabel('docs/b/two.md', paths)).toBe('two.md')
    expect(documentLabel('one.md', ['one.md'])).toBe('one.md')
  })

  it('is the full path for each of the paths that share a file name', () => {
    const paths = ['docs/a/plan.md', 'docs/b/plan.md', 'docs/c/other.md']
    expect(documentLabel('docs/a/plan.md', paths)).toBe('docs/a/plan.md')
    expect(documentLabel('docs/b/plan.md', paths)).toBe('docs/b/plan.md')
    expect(documentLabel('docs/c/other.md', paths)).toBe('other.md')
  })
})

describe('sameDocumentKey', () => {
  const doc = { kind: 'design', path: 'a.md', title: '', updated: 't1', flowPlan: 'p', doc: 'spec' } as const

  it('is true for the same live document at another stamp', () => {
    const prev = agentDocumentQueryKey('ADEVT', 690, doc, 'acme')
    expect(sameDocumentKey(prev, agentDocumentQueryKey('ADEVT', 690, { ...doc, updated: 't2' }, 'acme'))).toBe(true)
  })

  it('is false for another path, kind, item, project or namespace of live documents', () => {
    const prev = agentDocumentQueryKey('ADEVT', 690, doc, 'acme')
    expect(sameDocumentKey(prev, agentDocumentQueryKey('ADEVT', 690, { ...doc, path: 'b.md', updated: 't2' }, 'acme'))).toBe(false)
    expect(sameDocumentKey(prev, agentDocumentQueryKey('ADEVT', 690, { ...doc, kind: 'plan', updated: 't2' }, 'acme'))).toBe(false)
    expect(sameDocumentKey(prev, agentDocumentQueryKey('ADEVT', 691, { ...doc, updated: 't2' }, 'acme'))).toBe(false)
    expect(sameDocumentKey(prev, agentDocumentQueryKey('OTHER', 690, { ...doc, updated: 't2' }, 'acme'))).toBe(false)
    expect(sameDocumentKey(prev, agentDocumentQueryKey('ADEVT', 690, { ...doc, updated: 't2' }, 'beta'))).toBe(false)
  })

  it('is true for the same stored document at another updated_at and false for another document', () => {
    expect(sameDocumentKey(storedDocumentQueryKey('d1', 'u1'), storedDocumentQueryKey('d1', 'u2'))).toBe(true)
    expect(sameDocumentKey(storedDocumentQueryKey('d1', 'u1'), storedDocumentQueryKey('d2', 'u2'))).toBe(false)
    expect(sameDocumentKey(storedDocumentQueryKey('d1', 'u1', 'acme'), storedDocumentQueryKey('d1', 'u2'))).toBe(false)
  })

  it('is false without a previous key, and for keys of another shape', () => {
    expect(sameDocumentKey(undefined, storedDocumentQueryKey('d1', 'u1'))).toBe(false)
    expect(sameDocumentKey([], [])).toBe(false)
    expect(sameDocumentKey(storedDocumentQueryKey('d1', 'u1'), agentDocumentQueryKey('ADEVT', 690, doc))).toBe(false)
  })
})
