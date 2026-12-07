// Pure helpers for the memory facts panel and the file list's backfill line. Client-free (type
// imports only) so a Vitest suite can import it.
import type {
  MemoryFactSource,
  MemoryFactsState,
  MemoryFactsStatus,
  MemoryFileFacts,
  MemoryProposal,
} from '@/utils/memoryTypes'

/** The panel's header state: `paused` when the facts service is unreachable, else the file's own state. */
export type FactsHeader = 'paused' | MemoryFactsState

export function factsHeader(status: MemoryFactsStatus, facts: MemoryFileFacts): FactsHeader {
  return status.available ? facts.state : 'paused'
}

/** The backfill's progress in versions; null unless facts are on and the backfill hasn't caught up. */
export function backfillProgress(status: MemoryFactsStatus | null): { done: number; total: number } | null {
  if (!status || status.caught_up) return null
  return { done: status.versions_done, total: status.versions_total }
}

/** "v4" for a version of the file being shown, "other.md v2" for one of another file. */
export function sourceLabel(src: MemoryFactSource, currentPath: string): string {
  return src.path === currentPath ? `v${src.version}` : `${src.path} v${src.version}`
}

/** The proposals that rewrite the file at `path`, in the order given. */
export function proposalsTouching(proposals: MemoryProposal[], path: string): MemoryProposal[] {
  return proposals.filter((p) => p.files.some((f) => f.path === path))
}
