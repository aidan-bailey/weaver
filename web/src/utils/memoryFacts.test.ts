import { describe, expect, it } from 'vitest'
import { backfillProgress, factsHeader, sourceLabel } from './memoryFacts'
import type { MemoryFactsState, MemoryFactsStatus, MemoryFileFacts } from './memoryTypes'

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

describe('sourceLabel', () => {
  it('labels sources', () => {
    expect(sourceLabel({ path: 'a.md', version: 4, version_id: 'x' }, 'a.md')).toBe('v4')
    expect(sourceLabel({ path: 'notes/b.md', version: 2, version_id: 'y' }, 'a.md')).toBe('notes/b.md v2')
  })
})
