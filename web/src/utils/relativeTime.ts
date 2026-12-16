const SECOND = 1000
const MINUTE = 60 * SECOND
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

// Each unit below a year, its size, and how many of it make the next unit up.
const UNITS: readonly (readonly [Intl.RelativeTimeFormatUnit, number, number])[] = [
  ['second', SECOND, 60],
  ['minute', MINUTE, 60],
  ['hour', HOUR, 24],
  ['day', DAY, 30],
  ['month', 30 * DAY, 12],
]

/** A time worded against `now` (epoch ms) in `language`, such as "5 minutes ago"; '' when `iso` doesn't parse. */
export function relativeTime(iso: string, now: number, language: string): string {
  const then = Date.parse(iso)
  if (Number.isNaN(then)) return ''
  const diff = then - now
  const formatter = new Intl.RelativeTimeFormat(language, { numeric: 'auto' })
  // The unit is picked after rounding: 59.6 minutes is "1 hour ago", never "60 minutes ago".
  for (const [unit, size, perNext] of UNITS) {
    const value = Math.round(diff / size)
    if (Math.abs(value) < perNext) return formatter.format(value, unit)
  }
  return formatter.format(Math.round(diff / (365 * DAY)), 'year')
}

/** A `YYYY-MM-DD` date as its own calendar day in `language`; '' when malformed or no real day (February 31). */
export function localDate(date: string, language: string): string {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(date)
  if (!match) return ''
  const [year, month, dayOfMonth] = [Number(match[1]), Number(match[2]), Number(match[3])]
  const day = new Date(year, month - 1, dayOfMonth)
  // Date rolls an impossible day over into the next month or year: the parts then differ.
  if (day.getFullYear() !== year || day.getMonth() !== month - 1 || day.getDate() !== dayOfMonth) return ''
  return day.toLocaleDateString(language, { dateStyle: 'medium' })
}
