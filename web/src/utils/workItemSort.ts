/**
 * The sorts a work item list offers, and the sort a page shows and sends when the one it stored is not among them.
 * Pure: the pages and WorkItemFilters share it, so the menu and the request agree.
 */

export type SortOrder = 'asc' | 'desc'

/** The sort a list starts on and falls back to. */
export const DEFAULT_SORT: { sort: string; order: SortOrder } = { sort: 'created_at', order: 'desc' }

/** The sort keys the menu offers, in menu order; complexity only on a page that filters by it. */
export function sortOptionKeys(showComplexity: boolean): string[] {
  return [
    'created_at',
    'updated_at',
    'priority',
    ...(showComplexity ? ['complexity'] : []),
    'title',
    'type',
    'status',
    'item_number',
    'sla_target_at',
  ]
}

/**
 * The sort to show and send for a stored `sort` and `order`: those when the page offers the sort, else the default
 * sort and order. A page that falls back leaves the stored value as it is until the user picks a sort.
 */
export function shownSort(sort: string, order: SortOrder, offered: readonly string[]): { sort: string; order: SortOrder } {
  return offered.includes(sort) ? { sort, order } : { ...DEFAULT_SORT }
}
