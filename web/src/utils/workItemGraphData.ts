import type { RelatedItem, RelationEdge, WorkItem } from '@/api/workitems'

/** Items fetched per request; the API's page size for a list. */
export const GRAPH_PAGE_SIZE = 100
/** The most items the graph loads; a larger result is cut and flagged `truncated`. */
export const GRAPH_ITEM_CAP = 1000

/** The fields of a work item the graph reads; a global item also carries its namespace. */
export type GraphItem = Pick<
  WorkItem,
  | 'id'
  | 'display_id'
  | 'project_key'
  | 'item_number'
  | 'type'
  | 'title'
  | 'status'
  | 'status_category'
  | 'parent'
  | 'sub_item_summary'
  | 'blocker_summary'
  | 'priority'
  | 'complexity'
  | 'assignee_id'
  | 'description'
  | 'label_details'
  | 'milestone_id'
  | 'due_date'
  | 'created_at'
  | 'updated_at'
  | 'repositories'
> & { namespace_slug?: string }

/** One page of a list fetched with `include=relations`. */
export interface GraphPage<T> {
  data: T[]
  meta: { cursor: string; has_more: boolean; total: number }
  relations?: RelationEdge[]
  related_items?: RelatedItem[]
}

export interface GraphData<T> {
  items: T[]
  relations: RelationEdge[]
  /** Items at a relation's far end that are not among `items`. */
  relatedItems: RelatedItem[]
  /** The full count of matching items, which can exceed `items.length`. */
  total: number
  /** True when the cap left matching items unloaded. */
  truncated: boolean
}

/**
 * Follows the cursor page by page, joining the items, relations and related
 * items, until the API has no more pages, `cap` items are loaded, or a page
 * brings no cursor, the cursor it was fetched with, or no new item. The first
 * copy of anything seen twice wins, and a related item that is also a loaded
 * item is dropped, wherever the item came in.
 */
export async function collectGraphPages<T extends { id: string }>(
  fetchPage: (cursor: string | undefined) => Promise<GraphPage<T>>,
  cap = GRAPH_ITEM_CAP,
): Promise<GraphData<T>> {
  const items = new Map<string, T>()
  const relations = new Map<string, RelationEdge>()
  const related = new Map<string, RelatedItem>()
  let total = 0
  let truncated = false
  let cursor: string | undefined

  for (;;) {
    const page = await fetchPage(cursor)
    const before = items.size
    total = page.meta.total
    for (const row of page.data) {
      if (items.has(row.id)) continue
      if (items.size >= cap) {
        truncated = true
        break
      }
      items.set(row.id, row)
    }
    for (const rel of page.relations ?? []) if (!relations.has(rel.id)) relations.set(rel.id, rel)
    for (const item of page.related_items ?? []) if (!related.has(item.id)) related.set(item.id, item)

    if (items.size >= cap && page.meta.has_more) truncated = true
    if (!page.meta.has_more || items.size >= cap) break
    // Stop on a page that cannot lead anywhere new: with no cursor, the same cursor, or no new item
    // the API would answer the same page again (a NULL sort value at the page's end does this).
    if (!page.meta.cursor || page.meta.cursor === cursor || items.size === before) break
    cursor = page.meta.cursor
  }

  return {
    items: [...items.values()],
    relations: [...relations.values()],
    relatedItems: [...related.values()].filter((item) => !items.has(item.id)),
    total,
    truncated,
  }
}
