import type { MemoryVersion } from './memoryTypes'

export type PreviousVersion =
  | { kind: 'version'; version: MemoryVersion }
  | { kind: 'empty'; reason: 'first' | 'recreated' }
  | { kind: 'needs-more' }
  | { kind: 'none' }

/**
 * What a version diffs against. `versions` is newest first. A tombstone has nothing to diff
 * (`none`); a version whose next older row is a tombstone was recreated (`empty`, diffed
 * against nothing); with no older row loaded, more history may still exist (`needs-more`),
 * else the selected version is the first.
 */
export function previousVersion(versions: MemoryVersion[], selectedId: string, hasMore: boolean): PreviousVersion {
  const idx = versions.findIndex((v) => v.id === selectedId)
  if (idx === -1 || versions[idx].deleted) return { kind: 'none' }
  const older = versions[idx + 1]
  if (!older) return hasMore ? { kind: 'needs-more' } : { kind: 'empty', reason: 'first' }
  if (older.deleted) return { kind: 'empty', reason: 'recreated' }
  return { kind: 'version', version: older }
}

/** The newest version that is not a deletion, or null. `versions` is newest first. */
export function lastLiveVersion(versions: MemoryVersion[]): MemoryVersion | null {
  return versions.find((v) => !v.deleted) ?? null
}
