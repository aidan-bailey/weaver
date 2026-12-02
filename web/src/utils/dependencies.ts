// Blocking dependencies between work items. Blocked state is computed by the
// API from the blockers' current status; these helpers only read it.

/** A value of the list page's `dependency` filter. */
export type Dependency = 'blocked' | 'ready'

/** Open-blocker count the API reports on every work item. */
export interface BlockerSummary {
  open: number
}

/** Advice the API returns alongside a successful update. */
export interface WorkItemWarning {
  code: string
  blockers: string[]
  hidden_blockers: number
}

/** True when the item has at least one open blocker. */
export function isBlocked(item: { blocker_summary?: BlockerSummary | null }): boolean {
  return (item.blocker_summary?.open ?? 0) > 0
}

/**
 * True when moving the item from `fromCategory` to `toCategory` starts work on
 * a blocked item, which the UI confirms before sending. Moves between two
 * in-progress statuses don't count as starting.
 */
export function needsStartConfirm(
  item: { blocker_summary?: BlockerSummary | null },
  fromCategory: string,
  toCategory: string,
): boolean {
  return isBlocked(item) && toCategory === 'in_progress' && fromCategory !== 'in_progress'
}

/** Returns v as a Dependency, or undefined for anything else. */
export function parseDependency(v: string | null | undefined): Dependency | undefined {
  return v === 'blocked' || v === 'ready' ? v : undefined
}
