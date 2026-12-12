/** Formats an RFC 3339 time (the API sends UTC) for display. */
export type FormatTime = (iso: string) => string

/** localTimeFormatter is the app's time formatter: the browser's timezone, in the interface language. */
export function localTimeFormatter(language: string): FormatTime {
  return (iso) => new Date(iso).toLocaleString(language)
}
