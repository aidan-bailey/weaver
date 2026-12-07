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
  /** Set on `blocked_item_started`; null or absent on other warnings. */
  blockers?: string[] | null
  hidden_blockers?: number
  /** Set on `transition_action_failed`; every value is a string. */
  params?: Record<string, string>
  /** Params for translating `params.reason` as an `errors.<reason>` key. */
  reason_params?: Record<string, string>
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

/** The fields of a relation that say which side blocks which, and whether each side is open. */
export interface BlockingRelation {
  source_display_id: string
  target_display_id: string
  relation_type: string
  source_status_category: string
  target_status_category: string
}

function isOpenCategory(category: string): boolean {
  return category !== 'done' && category !== 'cancelled'
}

/** Whether the item on the other side of `r` blocks `current`, in either spelling. */
export function blocksItem(r: BlockingRelation, current: string): boolean {
  if (r.relation_type === 'blocks') return r.target_display_id === current
  if (r.relation_type === 'blocked_by') return r.source_display_id === current
  return false
}

/** Splits `current`'s relations into its open blockers and everything else, each keeping its order. */
export function groupRelations<R extends BlockingRelation>(
  relations: R[],
  current: string,
): { openBlockers: R[]; others: R[] } {
  const openBlockers: R[] = []
  const others: R[] = []
  for (const r of relations) {
    const otherCategory = r.source_display_id === current ? r.target_status_category : r.source_status_category
    if (blocksItem(r, current) && isOpenCategory(otherCategory)) openBlockers.push(r)
    else others.push(r)
  }
  return { openBlockers, others }
}

/** The category of the status named `name`, or '' when `statuses` doesn't hold it. */
export function statusCategory(statuses: { name: string; category: string }[] | undefined, name: string): string {
  return statuses?.find((s) => s.name === name)?.category ?? ''
}

/** How many of `items` would need the start confirm if each moved to `toStatus`. */
export function countNeedingStartConfirm(
  items: { status: string; blocker_summary?: BlockerSummary | null }[],
  statuses: { name: string; category: string }[] | undefined,
  toStatus: string,
): number {
  const to = statusCategory(statuses, toStatus)
  return items.filter((item) => needsStartConfirm(item, statusCategory(statuses, item.status), to)).length
}
