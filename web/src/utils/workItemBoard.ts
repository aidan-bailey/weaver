/**
 * Pure helpers for the work item board and list shared by the global and
 * project Items pages. Client-free (type-only imports of `@/api/*`) so Vitest
 * can import it.
 */
import type { WorkflowStatus } from '@/api/workflows'
import { STATUS_CATEGORIES, type StatusCategory } from './globalView'

export interface BoardColumn {
  key: string
  label: string
  category: string
}

/** One column per workflow status, in workflow order; the key is the status name. */
export function statusBoardColumns(statuses: WorkflowStatus[], label: (s: WorkflowStatus) => string): BoardColumn[] {
  return [...statuses]
    .sort((a, b) => a.position - b.position)
    .map((s) => ({ key: s.name, label: label(s), category: s.category }))
}

/**
 * `columns`, with a column added for each status an item holds that has none, so the board drops no
 * item: a project's board columns are its default workflow's, and an item of a type mapped to another
 * workflow can hold a status outside it. An added column takes its label and category from `known`
 * (a status no workflow knows: its name, and the item's category) and goes after the last column of
 * its category, or of an earlier one; added columns of one category are in position order.
 */
export function withHeldStatusColumns(
  columns: BoardColumn[],
  items: { status: string; status_category?: string }[],
  known: WorkflowStatus[],
  label: (s: WorkflowStatus) => string,
): BoardColumn[] {
  const have = new Set(columns.map((c) => c.key))
  const added: WorkflowStatus[] = []
  for (const item of items) {
    if (have.has(item.status)) continue
    have.add(item.status)
    added.push(known.find((s) => s.name === item.status) ?? {
      id: item.status,
      name: item.status,
      display_name: item.status,
      category: categoryColumnOf(item),
      position: Number.MAX_SAFE_INTEGER,
      color: null,
    })
  }
  if (added.length === 0) return columns
  const rank = (category: string) => {
    const i = STATUS_CATEGORIES.findIndex((c) => c === category)
    return i < 0 ? 0 : i
  }
  const out = [...columns]
  for (const s of added.sort((a, b) => a.position - b.position || a.name.localeCompare(b.name))) {
    let at = out.length
    while (at > 0 && rank(out[at - 1].category) > rank(s.category)) at--
    out.splice(at, 0, { key: s.name, label: label(s), category: s.category })
  }
  return out
}

/** One column per status category, in the order the global views show them. */
export function categoryBoardColumns(label: (c: StatusCategory) => string): BoardColumn[] {
  return STATUS_CATEGORIES.map((c) => ({ key: c, label: label(c), category: c }))
}

/** The category column an item belongs in; an empty or unknown category goes to `todo`. */
export function categoryColumnOf(item: { status_category?: string }): StatusCategory {
  return STATUS_CATEGORIES.find((c) => c === item.status_category) ?? 'todo'
}

/**
 * Bucket items into `columns`: one entry per column in column order, items in
 * input order. An item whose key matches no column is dropped.
 */
export function groupIntoColumns<T>(items: T[], columns: BoardColumn[], columnOf: (item: T) => string): Map<string, T[]> {
  const out = new Map<string, T[]>(columns.map((c) => [c.key, []]))
  for (const item of items) out.get(columnOf(item))?.push(item)
  return out
}

/** The first non-blank line of a description, without a heading marker or inline markdown characters. */
export function descriptionPreview(description: string): string {
  const line = description.split('\n').find((l) => l.trim() !== '')
  if (!line) return ''
  return line.trim().replace(/^#+\s+/, '').replace(/[*_~`[\]]/g, '')
}

export function isClosedCategory(category: string | undefined): boolean {
  return category === 'done' || category === 'cancelled'
}
