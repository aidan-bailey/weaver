import { describe, expect, it } from 'vitest'
import {
  backfillProgress,
  factsHeader,
  factsRefetchInterval,
  FACTS_POLL_MS,
  memoryListRefetchInterval,
  proposalsTouching,
  sourceLabel,
} from './memoryFacts'
import type { MemoryFactsState, MemoryFactsStatus, MemoryFileFacts, MemoryProposal } from './memoryTypes'

const st: MemoryFactsStatus = { available: true, caught_up: true, versions_total: 0, versions_done: 0, failed: 0 }
const ff = (state: MemoryFactsState): MemoryFileFacts => ({
  state,
  error: null,
  from_version_id: null,
  from_version: null,
  facts: [],
})

describe('factsHeader', () => {
  it('pauses when the service is unavailable', () => {
    expect(factsHeader({ ...st, available: false }, ff('current'))).toBe('paused')
  })

  it('passes the file state through', () => {
    expect(factsHeader(st, ff('too_large'))).toBe('too_large')
    expect(factsHeader(st, ff('failed'))).toBe('failed')
  })
})

describe('backfillProgress', () => {
  it('shows backfill only before catching up', () => {
    expect(backfillProgress({ ...st, caught_up: false, versions_done: 12, versions_total: 95 })).toEqual({ done: 12, total: 95 })
    expect(backfillProgress({ ...st, caught_up: true })).toBeNull()
    expect(backfillProgress(null)).toBeNull()
  })
})

describe('memoryListRefetchInterval', () => {
  it('polls every 10 s while the backfill has not caught up', () => {
    expect(FACTS_POLL_MS).toBe(10_000)
    expect(memoryListRefetchInterval({ facts: { ...st, caught_up: false } })).toBe(FACTS_POLL_MS)
  })

  it('does not poll once caught up, with facts off or with no list yet', () => {
    expect(memoryListRefetchInterval({ facts: st })).toBe(false)
    expect(memoryListRefetchInterval({ facts: null })).toBe(false)
    expect(memoryListRefetchInterval(undefined)).toBe(false)
  })
})

describe('factsRefetchInterval', () => {
  it('polls every 10 s while the file is being extracted', () => {
    expect(factsRefetchInterval(ff('extracting'))).toBe(FACTS_POLL_MS)
  })

  it('does not poll in any other state or with no facts yet', () => {
    for (const state of ['current', 'failed', 'too_large', 'not_extracted'] as const) {
      expect(factsRefetchInterval(ff(state))).toBe(false)
    }
    expect(factsRefetchInterval(undefined)).toBe(false)
  })
})

describe('sourceLabel', () => {
  it('labels sources', () => {
    expect(sourceLabel({ path: 'a.md', version: 4, version_id: 'x' }, 'a.md')).toBe('v4')
    expect(sourceLabel({ path: 'notes/b.md', version: 2, version_id: 'y' }, 'a.md')).toBe('notes/b.md v2')
  })
})

const prop = (id: string, ...paths: string[]): MemoryProposal => ({
  id,
  reason: '',
  created_at: '2026-12-07T00:00:00Z',
  stale: false,
  files: paths.map((path) => ({ path, base_version_id: `${path}-base`, base_version: 1, proposed_content: '' })),
  facts: [],
})

describe('proposalsTouching', () => {
  it('keeps only the proposals with a file at the path, in order', () => {
    const all = [prop('p1', 'a.md', 'b.md'), prop('p2', 'c.md'), prop('p3', 'b.md'), prop('p4', 'a.md')]
    expect(proposalsTouching(all, 'b.md').map((p) => p.id)).toEqual(['p1', 'p3'])
    expect(proposalsTouching(all, 'a.md').map((p) => p.id)).toEqual(['p1', 'p4'])
  })

  it('matches whole paths only and returns nothing for an unknown one', () => {
    const all = [prop('p1', 'notes/a.md')]
    expect(proposalsTouching(all, 'a.md')).toEqual([])
    expect(proposalsTouching([], 'a.md')).toEqual([])
  })
})
