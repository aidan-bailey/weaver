// Pure logic for item checks: the card on System Settings → Features and the
// Possible problems section on the item page.

import type { FindingKind, ItemFinding } from '@/api/itemChecks'

export type ItemChecksBlocker = 'semantic_search' | 'model_key'

/**
 * What stops the switch from being turned on: semantic search is named first
 * when both prerequisites are missing; null when neither is.
 */
export function itemChecksBlocker(semanticSearchOn: boolean, keySaved: boolean): ItemChecksBlocker | null {
  if (!semanticSearchOn) return 'semantic_search'
  if (!keySaved) return 'model_key'
  return null
}

// The reasons the worker writes into the paused state: the model provider's
// failure kinds, plus the two it finds before making a call.
export const PAUSED_REASONS: readonly string[] = [
  'key_rejected',
  'billing',
  'no_such_model',
  'rate_limited',
  'unavailable',
  'not_configured',
  'key_unreadable',
]

/** The i18n key for a paused reason; a reason this build doesn't know reads as unavailable. */
export function pausedReasonKey(reason: string): string {
  const known = PAUSED_REASONS.includes(reason) ? reason : 'unavailable'
  return `admin.features.itemChecks.paused.${known}`
}

const MESSAGE_LIMIT = 300

/** The provider's message cut to a readable length, with an ellipsis when it was longer. */
export function clipPausedMessage(message: string): string {
  const chars = Array.from(message.trim())
  if (chars.length <= MESSAGE_LIMIT) return chars.join('')
  return `${chars.slice(0, MESSAGE_LIMIT).join('').trimEnd()}…`
}

export const FINDING_KINDS: readonly FindingKind[] = ['duplicate', 'overlap', 'conflict', 'stale', 'self_stale']

/** The findings an item lists, split on whether they are dismissed; each side keeps the order given. */
export function splitFindings(findings: ItemFinding[]): { open: ItemFinding[]; dismissed: ItemFinding[] } {
  const open: ItemFinding[] = []
  const dismissed: ItemFinding[] = []
  for (const f of findings) (f.dismissed_at ? dismissed : open).push(f)
  return { open, dismissed }
}

/**
 * The i18n key of the Possible problems heading: the open count, or "No open
 * problems" when every finding the item has is dismissed. With no findings at
 * all (a failed load shows the section), the counted heading stays.
 */
export function problemsHeadingKey(openCount: number, dismissedCount: number): string {
  return openCount === 0 && dismissedCount > 0 ? 'itemChecks.problems.noneOpen' : 'itemChecks.problems.title'
}

/** The i18n key of the phrase that introduces a finding's other item. */
export function findingKindKey(kind: FindingKind): string {
  return `itemChecks.problems.kind.${kind}`
}

/**
 * The i18n keys that label a finding's two statements: an item's description
 * and its comments for a self-stale finding, this item and the other for the rest.
 */
export function findingStatementKeys(kind: FindingKind): [string, string] {
  return kind === 'self_stale'
    ? ['itemChecks.problems.description', 'itemChecks.problems.comments']
    : ['itemChecks.problems.here', 'itemChecks.problems.there']
}

/** A failed Dismiss or Restore: which finding it was for, what failed, and the findings' fetch time it saw. */
export interface FindingChangeFailure {
  findingId: string
  error: unknown
  updatedAt: number
}

/**
 * The failure to show under a finding's row: the one that names it, while the
 * findings are still the fetch it saw. A refetch (a later fetch time) makes the
 * failure stale, and a failure for another finding is not this row's.
 */
export function failedChangeFor(
  failure: FindingChangeFailure | null,
  findingId: string,
  updatedAt: number,
): FindingChangeFailure | null {
  return failure !== null && failure.findingId === findingId && failure.updatedAt === updatedAt ? failure : null
}
