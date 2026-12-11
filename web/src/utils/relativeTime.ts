const SECOND = 1000
const MINUTE = 60 * SECOND
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

/** A time worded against `now` (epoch ms) in `language`, such as "5 minutes ago"; '' when `iso` doesn't parse. */
export function relativeTime(iso: string, now: number, language: string): string {
  const then = Date.parse(iso)
  if (Number.isNaN(then)) return ''
  const diff = then - now
  const abs = Math.abs(diff)
  const formatter = new Intl.RelativeTimeFormat(language, { numeric: 'auto' })
  if (abs < MINUTE) return formatter.format(Math.round(diff / SECOND), 'second')
  if (abs < HOUR) return formatter.format(Math.round(diff / MINUTE), 'minute')
  if (abs < DAY) return formatter.format(Math.round(diff / HOUR), 'hour')
  if (abs < 30 * DAY) return formatter.format(Math.round(diff / DAY), 'day')
  if (abs < 365 * DAY) return formatter.format(Math.round(diff / (30 * DAY)), 'month')
  return formatter.format(Math.round(diff / (365 * DAY)), 'year')
}

/** A `YYYY-MM-DD` date as its own calendar day in `language`; '' when malformed. */
export function localDate(date: string, language: string): string {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(date)
  if (!match) return ''
  const day = new Date(Number(match[1]), Number(match[2]) - 1, Number(match[3]))
  if (Number.isNaN(day.getTime())) return ''
  return day.toLocaleDateString(language, { dateStyle: 'medium' })
}
