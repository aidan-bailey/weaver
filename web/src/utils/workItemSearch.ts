import type { SearchResult } from '@/api/search'

/** A work item search hit's title: the snippet's first line without its `[type]` prefix. */
export function parseWorkItemTitle(result: SearchResult): string {
  const s = result.snippet
  const m = s.match(/^\[(\w+)]\s*(.*)/)
  return (m ? m[2] : s).split('\n')[0]
}

export interface LinkableWorkItem {
  id: string
  displayId: string
  title: string
}

/**
 * The work items among `results` that can be linked from the current item:
 * those in `namespace` (every namespace when it is undefined), across all its
 * projects, minus the display IDs in `exclude`.
 */
export function linkableWorkItems(
  results: SearchResult[],
  { namespace, exclude }: { namespace: string | undefined; exclude: Set<string> },
): LinkableWorkItem[] {
  const out: LinkableWorkItem[] = []
  for (const r of results) {
    if (r.entity_type !== 'work_item' || !r.project_key || r.item_number == null) continue
    if (namespace && (r.namespace_slug || 'default') !== namespace) continue
    const displayId = `${r.project_key}-${r.item_number}`
    if (exclude.has(displayId)) continue
    out.push({ id: r.entity_id, displayId, title: parseWorkItemTitle(r) })
  }
  return out
}
