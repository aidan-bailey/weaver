import { describe, it, expect } from 'vitest'
import { lastLiveVersion, previousVersion } from './memoryHistory'
import type { MemoryVersion } from './memoryTypes'

function ver(n: number, deleted = false): MemoryVersion {
  return {
    id: `id${n}`,
    path: 'a.md',
    version: n,
    deleted,
    content_hash: deleted ? null : `h${n}`,
    author: 'claude',
    user: null,
    loom_workspace: null,
    loom_session: null,
    agent: null,
    created_at: '2026-01-01T00:00:00Z',
  }
}

describe('previousVersion', () => {
  it('returns the next older version', () => {
    const [v3, v2, v1] = [ver(3), ver(2), ver(1)]
    expect(previousVersion([v3, v2, v1], 'id3', false)).toEqual({ kind: 'version', version: v2 })
  })

  it('is empty/first for the oldest version when nothing more is loadable', () => {
    expect(previousVersion([ver(3), ver(2), ver(1)], 'id1', false)).toEqual({ kind: 'empty', reason: 'first' })
  })

  it('needs more history when the selected row is the last loaded one and more exists', () => {
    expect(previousVersion([ver(3), ver(2)], 'id2', true)).toEqual({ kind: 'needs-more' })
  })

  it('is empty/recreated when the next older row is a tombstone', () => {
    expect(previousVersion([ver(4), ver(3, true), ver(2)], 'id4', false)).toEqual({
      kind: 'empty',
      reason: 'recreated',
    })
  })

  it('is none for a tombstone', () => {
    expect(previousVersion([ver(4), ver(3, true), ver(2)], 'id3', false)).toEqual({ kind: 'none' })
  })

  it('needs more history when the selected id is not loaded yet and more exists', () => {
    expect(previousVersion([ver(2), ver(1)], 'missing', true)).toEqual({ kind: 'needs-more' })
    expect(previousVersion([], 'missing', true)).toEqual({ kind: 'needs-more' })
  })

  it('is not-found when the selected id is not loaded and nothing more can load', () => {
    expect(previousVersion([ver(2), ver(1)], 'missing', false)).toEqual({ kind: 'not-found' })
  })
})

describe('lastLiveVersion', () => {
  it('returns the newest non-tombstone', () => {
    const v2 = ver(2)
    expect(lastLiveVersion([ver(3, true), v2, ver(1)])).toBe(v2)
  })

  it('is null when there is none', () => {
    expect(lastLiveVersion([])).toBeNull()
    expect(lastLiveVersion([ver(1, true)])).toBeNull()
  })
})
