import type {
  ServerLogActorType,
  ServerLogEntry,
  ServerLogFilter,
  ServerLogKind,
  ServerLogOutcome,
  ServerLogRange,
  ServerLogScope,
  ServerLogStatusClass,
} from '@/api/serverLogs'
import { itemPath } from './globalView'

// Pure helpers for the server log pages. Types only come from the api module, so a test loads no axios.

/** The server's retention bounds (api/internal/service). */
export const RETENTION_DAYS_MIN = 1
export const RETENTION_DAYS_MAX = 3650
export const RETENTION_MB_MIN = 16
export const RETENTION_MB_MAX = 1048576

const KINDS: readonly ServerLogKind[] = ['api', 'action', 'task']
const ACTORS: readonly ServerLogActorType[] = ['user', 'api_key', 'system_key', 'agent_session', 'assistant', 'system', 'anonymous']
const STATUS_CLASSES: readonly ServerLogStatusClass[] = ['2xx', '3xx', '4xx', '5xx']
const OUTCOMES: readonly ServerLogOutcome[] = ['ok', 'error']
const RANGE_MS: Record<ServerLogRange, number> = {
  '15m': 15 * 60_000,
  '1h': 60 * 60_000,
  '24h': 24 * 60 * 60_000,
  '7d': 7 * 24 * 60 * 60_000,
}

/** The API rejects a `q` longer than this, in characters. */
const QUERY_MAX = 200
const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
// Case-sensitive like Go's time.Parse(time.RFC3339, …), which the API uses: a lower-case `t` or `z` is refused there.
const RFC3339_RE = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?(?:Z|([+-])(\d{2}):(\d{2}))$/
const METHOD_RE = /^[A-Za-z]{1,10}$/

/** URL params this module owns; a caller keeps every other param (e.g. tab). `entry` is the open detail's ID: the view reads and writes it, and it is not part of the filter. */
export const SERVER_LOG_PARAM_KEYS: readonly string[] = [
  'range', 'from', 'to', 'kind', 'actor', 'status', 'method', 'outcome', 'q', 'request', 'item', 'session', 'user', 'key', 'ns', 'entry',
]

function isOneOf<T extends string>(allowed: readonly T[], v: string): v is T {
  return (allowed as readonly string[]).includes(v)
}

/** The known values of a comma-separated list, without repeats; undefined when none is known. */
function listParam<T extends string>(raw: string | null, allowed: readonly T[]): T[] | undefined {
  if (!raw) return undefined
  const out: T[] = []
  for (const part of raw.split(',')) {
    const v = part.trim()
    if (isOneOf(allowed, v) && !out.includes(v)) out.push(v)
  }
  return out.length ? out : undefined
}

function textParam(raw: string | null): string | undefined {
  const v = raw?.trim()
  return v || undefined
}

function uuidParam(raw: string | null): string | undefined {
  const v = raw?.trim()
  return v && UUID_RE.test(v) ? v : undefined
}

interface ParsedTime {
  text: string
  /** Whole seconds since the epoch. */
  seconds: number
  /** The fraction of a second as nine digits, so equal-length strings compare as the instants do. */
  nanos: string
}

/** A time the API accepts (RFC 3339, real calendar and clock fields, no leap second) as text and instant; undefined for anything else. */
function parseTime(raw: string | null): ParsedTime | undefined {
  const text = raw?.trim()
  const m = text?.match(RFC3339_RE)
  if (!text || !m) return undefined
  const [year, month, day, hour, minute, second] = m.slice(1, 7).map(Number)
  const offsetHours = Number(m[9] ?? 0)
  const offsetMinutes = Number(m[10] ?? 0)
  const leap = year % 4 === 0 && (year % 100 !== 0 || year % 400 === 0)
  const monthDays = [31, leap ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31]
  if (month < 1 || month > 12 || day < 1 || day > monthDays[month - 1]) return undefined
  if (hour > 23 || minute > 59 || second > 59 || offsetHours > 23 || offsetMinutes > 59) return undefined
  // setUTCFullYear, since Date.UTC reads a year below 100 as 19xx.
  const at = new Date(0)
  at.setUTCFullYear(year, month - 1, day)
  at.setUTCHours(hour, minute, second, 0)
  const offsetSeconds = (offsetHours * 60 + offsetMinutes) * 60 * (m[8] === '-' ? -1 : 1)
  return { text, seconds: at.getTime() / 1000 - offsetSeconds, nanos: (m[7] ?? '').slice(0, 9).padEnd(9, '0') }
}

function isAfter(a: ParsedTime, b: ParsedTime): boolean {
  return a.seconds !== b.seconds ? a.seconds > b.seconds : a.nanos > b.nanos
}

/**
 * Reads the filter from the URL. A value the API would refuse is dropped, and `range` wins over `from` and `to`.
 * Each bound is checked alone: an out-of-order pair stays, for the range inputs to show (`serverLogApiParams` keeps it out of the request).
 */
export function serverLogFilterFromParams(params: URLSearchParams): ServerLogFilter {
  const filter: ServerLogFilter = {}
  const rangeRaw = params.get('range')
  if (rangeRaw && Object.hasOwn(RANGE_MS, rangeRaw)) {
    filter.range = rangeRaw as ServerLogRange
  } else {
    const from = parseTime(params.get('from'))
    const to = parseTime(params.get('to'))
    if (from) filter.from = from.text
    if (to) filter.to = to.text
  }
  const kind = listParam(params.get('kind'), KINDS)
  if (kind) filter.kind = kind
  const actor = listParam(params.get('actor'), ACTORS)
  if (actor) filter.actor = actor
  const status = listParam(params.get('status'), STATUS_CLASSES)
  if (status) filter.status = status
  const method = params.get('method')?.trim()
  if (method && METHOD_RE.test(method)) filter.method = method.toUpperCase()
  const outcome = params.get('outcome')
  if (outcome && isOneOf(OUTCOMES, outcome)) filter.outcome = outcome
  const q = textParam(params.get('q'))
  if (q) filter.q = Array.from(q).slice(0, QUERY_MAX).join('')
  const request = textParam(params.get('request'))
  if (request) filter.request = request
  const item = textParam(params.get('item'))
  if (item) filter.item = item
  const session = uuidParam(params.get('session'))
  if (session) filter.session = session
  const user = uuidParam(params.get('user'))
  if (user) filter.user = user
  const key = uuidParam(params.get('key'))
  if (key) filter.key = key
  const ns = textParam(params.get('ns'))
  if (ns) filter.namespace = ns
  return filter
}

/** Writes the filter's non-empty values; a range replaces `from` and `to`. Never writes a default. */
export function serverLogFilterToParams(filter: ServerLogFilter): URLSearchParams {
  const params = new URLSearchParams()
  if (filter.range) {
    params.set('range', filter.range)
  } else {
    if (filter.from) params.set('from', filter.from)
    if (filter.to) params.set('to', filter.to)
  }
  if (filter.kind?.length) params.set('kind', filter.kind.join(','))
  if (filter.actor?.length) params.set('actor', filter.actor.join(','))
  if (filter.status?.length) params.set('status', filter.status.join(','))
  if (filter.method) params.set('method', filter.method)
  if (filter.outcome) params.set('outcome', filter.outcome)
  if (filter.q) params.set('q', filter.q)
  if (filter.request) params.set('request', filter.request)
  if (filter.item) params.set('item', filter.item)
  if (filter.session) params.set('session', filter.session)
  if (filter.user) params.set('user', filter.user)
  if (filter.key) params.set('key', filter.key)
  if (filter.namespace) params.set('ns', filter.namespace)
  return params
}

/** Writes filter into a copy of current, replacing only the owned keys (so the open entry is cleared with the filter). */
export function mergeServerLogParams(current: URLSearchParams, filter: ServerLogFilter): URLSearchParams {
  const next = new URLSearchParams(current)
  for (const key of SERVER_LOG_PARAM_KEYS) next.delete(key)
  for (const [key, value] of serverLogFilterToParams(filter)) next.append(key, value)
  return next
}

/**
 * The API's query params: a range becomes `from` relative to `now`; the namespace is dropped for a namespace scope.
 * A `from` after `to` sends neither, since the API refuses such a pair.
 */
export function serverLogApiParams(filter: ServerLogFilter, scope: ServerLogScope, now: Date): Record<string, string> {
  const params: Record<string, string> = {}
  if (filter.range) {
    params.from = new Date(now.getTime() - RANGE_MS[filter.range]).toISOString()
  } else {
    const from = parseTime(filter.from ?? null)
    const to = parseTime(filter.to ?? null)
    if (!(from && to && isAfter(from, to))) {
      if (filter.from) params.from = filter.from
      if (filter.to) params.to = filter.to
    }
  }
  if (filter.kind?.length) params.kind = filter.kind.join(',')
  if (filter.actor?.length) params.actor_type = filter.actor.join(',')
  if (filter.status?.length) params.status_class = filter.status.join(',')
  if (filter.method) params.method = filter.method
  if (filter.outcome) params.outcome = filter.outcome
  if (filter.q) params.q = filter.q
  if (filter.request) params.request_id = filter.request
  if (filter.item) params.item = filter.item
  if (filter.session) params.session_id = filter.session
  if (filter.user) params.user = filter.user
  if (filter.key) params.key_id = filter.key
  if (filter.namespace && scope.kind === 'system') params.namespace = filter.namespace
  return params
}

function parseBoundedInt(text: string, min: number, max: number): number | null {
  const v = text.trim()
  if (!/^\d+$/.test(v)) return null
  const n = Number(v)
  return n >= min && n <= max ? n : null
}

/** A plain base-10 whole number of days within the server's bounds, else null. Surrounding whitespace is ignored. */
export function parseRetentionDays(text: string): number | null {
  return parseBoundedInt(text, RETENTION_DAYS_MIN, RETENTION_DAYS_MAX)
}

/** A plain base-10 whole number of megabytes within the server's bounds, else null. Surrounding whitespace is ignored. */
export function parseRetentionMB(text: string): number | null {
  return parseBoundedInt(text, RETENTION_MB_MIN, RETENTION_MB_MAX)
}

/** "38 ms", "1.2 s", "2 m 05 s". */
export function formatLogDuration(ms: number): string {
  const v = Number.isFinite(ms) && ms > 0 ? ms : 0
  if (Math.round(v) < 1000) return `${Math.round(v)} ms`
  if (v < 59_950) return `${(v / 1000).toFixed(1)} s`
  const total = Math.round(v / 1000)
  return `${Math.floor(total / 60)} m ${String(total % 60).padStart(2, '0')} s`
}

const BYTE_UNITS = ['B', 'KB', 'MB', 'GB', 'TB'] as const

/** "900 KB", "412 MB", "1.3 GB": binary units, one decimal below 100. */
export function formatLogBytes(bytes: number): string {
  let value = Number.isFinite(bytes) && bytes > 0 ? bytes : 0
  let unit = 0
  while (value >= 1024 && unit < BYTE_UNITS.length - 1) {
    value /= 1024
    unit++
  }
  const text = (v: number, u: number) => (u === 0 || v >= 100 ? String(Math.round(v)) : v.toFixed(1).replace(/\.0$/, ''))
  // 1048575 B is 1023.999 KB, which rounds to "1024 KB": show it in the next unit instead.
  if (unit < BYTE_UNITS.length - 1 && Number(text(value, unit)) >= 1024) {
    value /= 1024
    unit++
  }
  return `${text(value, unit)} ${BYTE_UNITS[unit]}`
}

/** What the "What" column shows: method and route for an API request, else the name. */
export function logSummary(entry: ServerLogEntry): string {
  if (entry.kind === 'api' && entry.method) return `${entry.method} ${entry.name}`
  return entry.name
}

/** The filters that name one thing, as the filter bar's chips show them. */
export type ServerLogChipKey = 'request' | 'item' | 'session' | 'user' | 'key'

/** What a chip shows for its value: the email or key name of a loaded entry with that user or key ID, else the value as it is. */
export function chipValueLabel(key: ServerLogChipKey, value: string, entries: readonly ServerLogEntry[]): string {
  if (key === 'user') return entries.find((e) => e.user_id === value && e.user_email)?.user_email || value
  if (key === 'key') return entries.find((e) => e.key_id === value && e.key_name)?.key_name || value
  return value
}

/** The page of the item an entry names, or undefined unless it has both a namespace slug and a display ID of the form `KEY-12`. Never built from the entry's `path`. */
export function logItemPath(entry: Pick<ServerLogEntry, 'namespace_slug' | 'item_display_id'>): string | undefined {
  const { namespace_slug: slug, item_display_id: displayId } = entry
  if (!slug || !displayId) return undefined
  const match = /^([A-Za-z0-9][A-Za-z0-9_-]*)-(\d+)$/.exec(displayId)
  return match ? itemPath(slug, match[1], Number(match[2])) : undefined
}

function pad2(n: number): string {
  return String(n).padStart(2, '0')
}

/** An ISO time as the value of a `datetime-local` input (the user's local time, to the minute); '' when it is not a time. */
export function isoToLocalInput(iso: string | undefined): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return ''
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}T${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}

/**
 * The UTC ISO string of a `datetime-local` value, read as the user's local time; undefined when it is empty or not a time.
 * With `endOfMinute` (a "To" bound), a minute-precise value stands for its whole minute, through :59.999, so "to 14:05" keeps 14:05:30;
 * `isoToLocalInput` still shows that minute. A value that carries seconds is taken exactly.
 */
export function localInputToIso(value: string, endOfMinute = false): string | undefined {
  if (!value) return undefined
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return undefined
  if (endOfMinute && /T\d{2}:\d{2}$/.test(value)) d.setTime(d.getTime() + 59_999)
  return d.toISOString()
}

export type LogColumnKey = 'time' | 'kind' | 'actor' | 'what' | 'result' | 'took'

/** The fixed widths, in rem, of the log table's columns; `ServerLogsView` sets the same widths as classes (w-52, w-20, w-48, w-20, w-24). */
const LOG_COLUMN_REM = { time: 13, kind: 5, actor: 12, result: 5, took: 6 } as const

/** Time's width in rem when the table is too narrow even for Time, What and Result at full width: the date and the clock wrap onto two lines (class w-28). */
const LOG_NARROW_TIME_REM = 7

/** The room the flexible What column keeps, in rem. */
export const LOG_WHAT_MIN_REM = 10

/** What a table that is short of room gives up first. Time, What and Result always stay. */
const LOG_DROP_ORDER = ['kind', 'took', 'actor'] as const

const LOG_COLUMN_ORDER: readonly LogColumnKey[] = ['time', 'kind', 'actor', 'what', 'result', 'took']

/**
 * The columns that fit a table `widthPx` wide, in display order, and whether Time must be the narrow one.
 * `DataTable` is table-fixed, so every fixed width comes out of What: columns are dropped (Kind, then Took,
 * then Actor) until What keeps its minimum, and then Time narrows. `remPx` is the page's rem in pixels (the
 * font-size preference scales it). An unknown width (not measured yet) shows everything.
 */
export function logColumnLayout(widthPx: number | undefined, remPx = 16): { columns: LogColumnKey[]; narrowTime: boolean } {
  if (widthPx === undefined) return { columns: [...LOG_COLUMN_ORDER], narrowTime: false }
  const dropped = new Set<LogColumnKey>()
  let narrowTime = false
  const room = () => {
    const fixed = (Object.keys(LOG_COLUMN_REM) as (keyof typeof LOG_COLUMN_REM)[])
      .filter((key) => !dropped.has(key))
      .reduce((sum, key) => sum + (key === 'time' && narrowTime ? LOG_NARROW_TIME_REM : LOG_COLUMN_REM[key]), 0)
    return widthPx / remPx - fixed
  }
  for (const key of LOG_DROP_ORDER) {
    if (room() >= LOG_WHAT_MIN_REM) break
    dropped.add(key)
  }
  if (room() < LOG_WHAT_MIN_REM) narrowTime = true
  return { columns: LOG_COLUMN_ORDER.filter((key) => !dropped.has(key)), narrowTime }
}

/** How long after its first scroll to the open entry's panel the view may scroll to it again: the rows still change height while the columns settle. */
export const PANEL_RESCROLL_MS = 2000

/** The view's record of its scroll to the open entry's panel: which entry, when, and whether the user has scrolled since. */
export interface PanelScroll {
  id: string
  at: number
  moved: boolean
}

/**
 * Whether the view scrolls to the open entry's panel now. The panel stands under the table below xl, and opens out of sight.
 * Not while the list or the entry is loading. The first scroll to an entry always happens; a later one, for a layout change,
 * only within `PANEL_RESCROLL_MS` of the first and only if the user has not scrolled since (wheel, touch or key): that
 * is the user's page then.
 */
export function shouldScrollToPanel(input: {
  entryId: string | undefined
  panelBeside: boolean
  pending: boolean
  scrolled: PanelScroll | undefined
  now: number
}): boolean {
  const { entryId, panelBeside, pending, scrolled, now } = input
  if (!entryId || panelBeside || pending) return false
  if (scrolled?.id !== entryId) return true
  return !scrolled.moved && now - scrolled.at <= PANEL_RESCROLL_MS
}
