/** The minutes an administrator may set a GitHub sync interval to that the settings show in minutes (1 to 1440). */
export const SYNC_MINUTES_RANGE = [1, 1440] as const

/** The text a minutes field shows for an interval in seconds. */
export function formatSyncMinutes(seconds: number): string {
  return String(Math.ceil(seconds / 60))
}

/**
 * The seconds a minutes field stands for, or null when its text is not a number of minutes in `range`. While the
 * text still reads as what `stored` (the server's seconds) is shown as, the stored seconds are returned unchanged, so
 * saving another field never rewrites an interval that is not a whole number of minutes.
 */
export function syncMinutesToSeconds(text: string, range: readonly [number, number], stored?: number): number | null {
  const trimmed = text.trim()
  if (!/^[0-9]+$/.test(trimmed)) return null
  const minutes = Number(trimmed)
  if (minutes < range[0] || minutes > range[1]) return null
  if (stored !== undefined && minutes === Number(formatSyncMinutes(stored))) return stored
  return minutes * 60
}
