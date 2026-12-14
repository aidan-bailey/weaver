/** Formats an RFC 3339 time (the API sends UTC) for display. */
export type FormatTime = (iso: string) => string

/** localTimeFormatter is the app's time formatter: the browser's timezone, in the interface language. */
export function localTimeFormatter(language: string): FormatTime {
  return (iso) => new Date(iso).toLocaleString(language)
}

/** localDateFormatter formats an RFC 3339 time as a date in the browser's timezone, in the interface language. */
export function localDateFormatter(language: string): FormatTime {
  return (iso) => new Date(iso).toLocaleDateString(language, { day: 'numeric', month: 'short', year: 'numeric' })
}
