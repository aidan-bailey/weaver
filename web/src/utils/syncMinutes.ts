/** The minutes an administrator may set a GitHub sync interval to that the settings show in minutes (1 to 1440). */
export const SYNC_MINUTES_RANGE = [1, 1440] as const

/**
 * A number of minutes: digits, with up to two decimals after one dot or one comma. A phone keypad in a comma locale
 * has no dot, so the comma is a decimal separator; a grouped number (1.234,5) is refused, never guessed at.
 */
const MINUTES_TEXT = /^[0-9]+([.,][0-9]{1,2})?$/

/**
 * The text a minutes field shows for an interval in seconds: decimal minutes with up to two decimals and no trailing
 * zeros (90 s is 1.5, 100 s is 1.67). Two decimals of a minute are finer than a second, so the text always converts
 * back to the same whole seconds.
 */
export function formatSyncMinutes(seconds: number): string {
  return String(Math.round((seconds / 60) * 100) / 100)
}

/**
 * The seconds a minutes field stands for, or null when its text is not a number of minutes in `range`. While the
 * text still reads as what `stored` (the server's seconds) is shown as, the stored seconds are returned exactly, so
 * saving another field never rewrites an interval the field does not show to the second. Any other text is
 * minutes × 60, rounded to whole seconds.
 */
export function syncMinutesToSeconds(text: string, range: readonly [number, number], stored?: number): number | null {
  const trimmed = text.trim()
  if (!MINUTES_TEXT.test(trimmed)) return null
  const minutes = Number(trimmed.replace(',', '.'))
  if (stored !== undefined && minutes === Number(formatSyncMinutes(stored))) return stored
  const seconds = Math.round(minutes * 60)
  return seconds >= range[0] * 60 && seconds <= range[1] * 60 ? seconds : null
}
