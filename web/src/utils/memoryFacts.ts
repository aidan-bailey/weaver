// Pure helpers for the memory facts panel and the file list's backfill line. Client-free (type
// imports only) so a Vitest suite can import it.
import type {
  MemoryFactSource,
  MemoryFactsState,
  MemoryFactsStatus,
  MemoryFileFacts,
  MemoryList,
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

/** How often the memory queries refetch while the facts backfill is running. */
export const FACTS_POLL_MS = 10_000

/** Poll the memory list while the facts backfill has not caught up, so its progress line moves. */
export function memoryListRefetchInterval(list: Pick<MemoryList, 'facts'> | undefined): number | false {
  return list?.facts && !list.facts.caught_up ? FACTS_POLL_MS : false
}

/** Poll a file's facts while they are being extracted, so the panel leaves "Extracting…" by itself. */
export function factsRefetchInterval(facts: Pick<MemoryFileFacts, 'state'> | undefined): number | false {
  return facts?.state === 'extracting' ? FACTS_POLL_MS : false
}

/** "v4" for a version of the file being shown, "other.md v2" for one of another file. */
export function sourceLabel(src: MemoryFactSource, currentPath: string): string {
  return src.path === currentPath ? `v${src.version}` : `${src.path} v${src.version}`
}

/** The proposals that rewrite the file at `path`, in the order given. */
export function proposalsTouching(proposals: MemoryProposal[], path: string): MemoryProposal[] {
  return proposals.filter((p) => p.files.some((f) => f.path === path))
}
