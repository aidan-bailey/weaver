/**
 * Pure rules shared by every milestone view: the progress percentage and how a
 * due date reads. Client-free so Vitest can import it.
 */

/** Closed items as a whole percentage of the total; 0 for a milestone with no items. */
export function progressPercent(closed: number, total: number): number {
  return total > 0 ? Math.round((closed / total) * 100) : 0
}

const DAY_MS = 1000 * 60 * 60 * 24
const DUE_SOON_DAYS = 7

export type DueDateStatus =
  | { kind: 'date'; tone: 'muted' }
  | { kind: 'overdue'; tone: 'red'; days: number }
  | { kind: 'dueToday'; tone: 'yellow' }
  | { kind: 'dueIn'; tone: 'yellow'; days: number }

/**
 * How a `YYYY-MM-DD` due date reads: a closed milestone, or one more than a week
 * out, shows the plain date; otherwise it counts down or up from `today`.
 */
export function dueDateStatus(dueDate: string, isClosed: boolean, today = new Date()): DueDateStatus {
  if (isClosed) return { kind: 'date', tone: 'muted' }
  const midnight = new Date(today)
  midnight.setHours(0, 0, 0, 0)
  const due = new Date(dueDate + 'T00:00:00')
  const diffDays = Math.round((due.getTime() - midnight.getTime()) / DAY_MS)
  if (diffDays < 0) return { kind: 'overdue', tone: 'red', days: Math.abs(diffDays) }
  if (diffDays === 0) return { kind: 'dueToday', tone: 'yellow' }
  if (diffDays <= DUE_SOON_DAYS) return { kind: 'dueIn', tone: 'yellow', days: diffDays }
  return { kind: 'date', tone: 'muted' }
}
