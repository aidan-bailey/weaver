export const ISSUE_SYNC_MIN_MINUTES = 1
export const ISSUE_SYNC_MAX_MINUTES = 1440

/** Whole minutes for an interval in seconds: rounded up, at least 1 (an environment default under a minute shows as 1), at most 1440. */
export function minutesFromSeconds(seconds: number): number {
  return Math.min(ISSUE_SYNC_MAX_MINUTES, Math.max(ISSUE_SYNC_MIN_MINUTES, Math.ceil(seconds / 60)))
}

/** The minutes in `text` (surrounding spaces ignored), or null unless it is ASCII digits only and 1 to 1440. */
export function parseSyncMinutes(text: string): number | null {
  const trimmed = text.trim()
  if (!/^[0-9]+$/.test(trimmed)) return null
  const minutes = Number(trimmed)
  return minutes >= ISSUE_SYNC_MIN_MINUTES && minutes <= ISSUE_SYNC_MAX_MINUTES ? minutes : null
}
