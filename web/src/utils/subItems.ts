/** Rollup counts of a work item's direct sub-items. */
export interface SubItemSummary {
  total: number
  completed: number
  /** Direct sub-items that are open and have an open blocker. */
  blocked?: number
}

export type TaskListLineClassification =
  | { kind: 'unchecked'; title: string }
  | { kind: 'checked'; title: string }
  | { kind: 'sub_item_ref'; displayId: string; checked: boolean }
  | { kind: 'other' }

const TASK_LIST_LINE_RE = /^\s*[-*+]\s+\[([ xX])\]\s+(.+)$/
const DISPLAY_ID_RE = /^[A-Z][A-Z0-9_]*-\d+$/

/**
 * Classifies a single Markdown line from a work item description as an
 * unchecked checkbox, a checked checkbox, a linked sub-item reference, or
 * non-task-list content.
 */
export function classifyTaskListLine(line: string): TaskListLineClassification {
  const normalized = line.replace(/\r$/, '')
  const match = TASK_LIST_LINE_RE.exec(normalized)
  if (!match) {
    return { kind: 'other' }
  }

  const checked = match[1] === 'x' || match[1] === 'X'
  const title = match[2].trim()
  if (!title) {
    return { kind: 'other' }
  }

  if (DISPLAY_ID_RE.test(title)) {
    return { kind: 'sub_item_ref', displayId: title, checked }
  }

  return checked ? { kind: 'checked', title } : { kind: 'unchecked', title }
}

/**
 * Maps UI hierarchy filter selections (`top_level`, `sub_items`, `has_sub_items`)
 * to work item list query parameters. Mutually exclusive `top_level` and
 * `sub_items` cancel out rather than producing an unsatisfiable query.
 */
export function hierarchyToQueryParams(
  hierarchy?: string[],
): { has_parent?: boolean; has_sub_items?: boolean } {
  if (!hierarchy || hierarchy.length === 0) {
    return {}
  }

  const selected = new Set(hierarchy)
  const params: { has_parent?: boolean; has_sub_items?: boolean } = {}

  const wantsTopLevel = selected.has('top_level')
  const wantsSubItems = selected.has('sub_items')
  if (wantsTopLevel && !wantsSubItems) {
    params.has_parent = false
  } else if (wantsSubItems && !wantsTopLevel) {
    params.has_parent = true
  }

  if (selected.has('has_sub_items')) {
    params.has_sub_items = true
  }

  return params
}

/** Returns the number of incomplete direct sub-items, clamped at zero. */
export function remainingSubItems(summary?: SubItemSummary | null): number {
  if (!summary) {
    return 0
  }
  return Math.max(0, summary.total - summary.completed)
}

/** Returns true if the work item has one or more incomplete direct sub-items. */
export function hasIncompleteSubItems(summary?: SubItemSummary | null): boolean {
  return remainingSubItems(summary) > 0
}

export interface BulkUpdateErrorItem {
  itemNumber: number
  displayId?: string
  message: string
  error?: unknown
}

interface APIErrorShape {
  response?: {
    data?: {
      error?: {
        error_key?: string
        params?: Record<string, string>
        message?: string
      }
    }
  }
}

/**
 * Formats failed bulk work-item update entries into a localized error message.
 * Keyed API errors (such as `sub_items_incomplete`) are rendered using their
 * localized `errors.<error_key>` translation so they are never masked behind
 * the generic invalid-transition message.
 */
export function formatBulkUpdateErrors(
  failed: BulkUpdateErrorItem[],
  resolveDisplayId: (itemNumber: number) => string,
  t: (key: string, params?: Record<string, unknown>) => string,
): string {
  const genericIds: string[] = []
  const keyedMessages: string[] = []

  for (const entry of failed) {
    const label = entry.displayId ?? resolveDisplayId(entry.itemNumber)
    const apiErr = (entry.error as APIErrorShape | undefined)?.response?.data?.error
    const errorKey = apiErr?.error_key
    if (errorKey) {
      const i18nKey = `errors.${errorKey}`
      const translated = t(i18nKey, apiErr.params ?? {})
      if (translated !== i18nKey) {
        keyedMessages.push(`${label}: ${translated}`)
        continue
      }
    }
    genericIds.push(label)
  }

  const parts: string[] = []
  if (keyedMessages.length > 0) {
    parts.push(...keyedMessages)
  }
  if (genericIds.length > 0) {
    parts.push(t('workitems.bulk.transitionError', { items: genericIds.join(', ') }))
  }
  return parts.join(' ')
}
