import { describe, it, expect } from 'vitest'
import type { ServerLogEntry, ServerLogFilter } from '@/api/serverLogs'
import {
  RETENTION_DAYS_MAX,
  RETENTION_DAYS_MIN,
  RETENTION_MB_MAX,
  RETENTION_MB_MIN,
  SERVER_LOG_PARAM_KEYS,
  chipValueLabel,
  formatLogBytes,
  formatLogDuration,
  isoToLocalInput,
  localInputToIso,
  logColumnLayout,
  logItemPath,
  logSummary,
  mergeServerLogParams,
  parseRetentionDays,
  parseRetentionMB,
  serverLogApiParams,
  serverLogFilterFromParams,
  serverLogFilterToParams,
  shouldScrollToPanel,
} from './serverLogs'

const UUID_A = '0193f1a2-7b3c-7d4e-8f50-123456789abc'
const UUID_B = '0193f1a2-7b3c-7d4e-8f50-123456789abd'
const UUID_C = '0193f1a2-7b3c-7d4e-8f50-123456789abe'

const fullRangeFilter: ServerLogFilter = {
  range: '24h',
  kind: ['api', 'task'],
  actor: ['user', 'agent_session'],
  status: ['4xx', '5xx'],
  method: 'PATCH',
  outcome: 'error',
  q: 'items',
  request: 'req-123',
  item: 'PROJ-23',
  session: UUID_A,
  user: UUID_B,
  key: UUID_C,
  namespace: 'acme',
}

describe('serverLogFilterFromParams', () => {
  it('reads every key', () => {
    const params = new URLSearchParams({
      range: '24h',
      kind: 'api,task',
      actor: 'user,agent_session',
      status: '4xx,5xx',
      method: 'PATCH',
      outcome: 'error',
      q: 'items',
      request: 'req-123',
      item: 'PROJ-23',
      session: UUID_A,
      user: UUID_B,
      key: UUID_C,
      ns: 'acme',
    })
    expect(serverLogFilterFromParams(params)).toEqual(fullRangeFilter)
  })

  it('reads an absolute from and to when there is no range', () => {
    const params = new URLSearchParams({ from: '2026-12-13T10:00:00Z', to: '2026-12-13T11:00:00.000Z' })
    expect(serverLogFilterFromParams(params)).toEqual({ from: '2026-12-13T10:00:00Z', to: '2026-12-13T11:00:00.000Z' })
  })

  it('drops unknown values', () => {
    expect(serverLogFilterFromParams(new URLSearchParams('kind=api,bogus'))).toEqual({ kind: ['api'] })
    expect(serverLogFilterFromParams(new URLSearchParams('kind=bogus'))).toEqual({})
    expect(serverLogFilterFromParams(new URLSearchParams('actor=user,nobody'))).toEqual({ actor: ['user'] })
    expect(serverLogFilterFromParams(new URLSearchParams('status=9xx')).status).toBeUndefined()
    expect(serverLogFilterFromParams(new URLSearchParams('outcome=maybe')).outcome).toBeUndefined()
    expect(serverLogFilterFromParams(new URLSearchParams('range=1y')).range).toBeUndefined()
    expect(serverLogFilterFromParams(new URLSearchParams('session=not-a-uuid')).session).toBeUndefined()
    expect(serverLogFilterFromParams(new URLSearchParams('user=not-a-uuid')).user).toBeUndefined()
    expect(serverLogFilterFromParams(new URLSearchParams('key=not-a-uuid')).key).toBeUndefined()
    const bad = serverLogFilterFromParams(new URLSearchParams('from=yesterday&to=tomorrow'))
    expect(bad.from).toBeUndefined()
    expect(bad.to).toBeUndefined()
  })

  it('drops a time with an impossible date or clock, or in the wrong case', () => {
    const dropped = [
      '2026-02-30T10:00:00Z',
      '2026-02-29T10:00:00Z',
      '2026-04-31T10:00:00Z',
      '2026-13-01T10:00:00Z',
      '2026-00-10T10:00:00Z',
      '2026-01-00T10:00:00Z',
      '2026-12-13t10:00:00Z',
      '2026-12-13T10:00:00z',
      '2026-12-13T24:00:00Z',
      '2026-12-13T10:60:00Z',
      '2026-12-13T10:00:60Z',
      '2026-12-13T10:00:00+24:00',
      '2026-12-13T10:00:00+01:60',
    ]
    for (const from of dropped) {
      expect(serverLogFilterFromParams(new URLSearchParams({ from })).from, from).toBeUndefined()
      expect(serverLogFilterFromParams(new URLSearchParams({ to: from })).to, from).toBeUndefined()
    }
  })

  it('keeps a leap day, a numeric offset and fractional seconds', () => {
    for (const from of ['2028-02-29T10:00:00Z', '2026-12-13T10:00:00+05:30', '2026-12-13T10:00:00-23:59', '2026-12-13T23:59:59.123456789Z']) {
      expect(serverLogFilterFromParams(new URLSearchParams({ from })).from, from).toBe(from)
    }
  })

  it('keeps an out-of-order pair, so the custom range inputs keep what was typed', () => {
    const reversed = { from: '2026-12-13T11:00:01Z', to: '2026-12-13T11:00:00Z' }
    expect(serverLogFilterFromParams(new URLSearchParams(reversed))).toEqual(reversed)
  })

  it('keeps equal from and to, and keeps the other bound when one is dropped', () => {
    const same = { from: '2026-12-13T10:00:00Z', to: '2026-12-13T12:00:00+02:00' }
    expect(serverLogFilterFromParams(new URLSearchParams(same))).toEqual(same)
    expect(serverLogFilterFromParams(new URLSearchParams({ from: '2026-02-30T10:00:00Z', to: '2026-12-13T10:00:00Z' }))).toEqual({
      to: '2026-12-13T10:00:00Z',
    })
  })

  it('prefers range over from and to', () => {
    const params = new URLSearchParams({ range: '1h', from: '2026-12-13T10:00:00Z', to: '2026-12-13T11:00:00Z' })
    expect(serverLogFilterFromParams(params)).toEqual({ range: '1h' })
  })

  it('keeps from and to when the range is unknown', () => {
    const params = new URLSearchParams({ range: '1y', from: '2026-12-13T10:00:00Z' })
    expect(serverLogFilterFromParams(params)).toEqual({ from: '2026-12-13T10:00:00Z' })
  })

  it('ignores params it does not own', () => {
    const filter = serverLogFilterFromParams(new URLSearchParams('tab=logs&kind=api&page=3'))
    expect(filter).toEqual({ kind: ['api'] })
  })

  it('does not put the open entry in the filter', () => {
    expect(serverLogFilterFromParams(new URLSearchParams(`entry=${UUID_A}`))).toEqual({})
    expect(SERVER_LOG_PARAM_KEYS).toContain('entry')
  })
})

describe('serverLogFilterToParams', () => {
  it('round-trips', () => {
    expect(serverLogFilterFromParams(serverLogFilterToParams(fullRangeFilter))).toEqual(fullRangeFilter)
    const absolute: ServerLogFilter = { ...fullRangeFilter, range: undefined, from: '2026-12-13T10:00:00Z', to: '2026-12-13T11:00:00Z' }
    expect(serverLogFilterFromParams(serverLogFilterToParams(absolute))).toEqual(absolute)
  })

  it('writes lists comma-separated under the URL names', () => {
    const params = serverLogFilterToParams({ kind: ['api', 'task'], namespace: 'none', session: UUID_A })
    expect(params.get('kind')).toBe('api,task')
    expect(params.get('ns')).toBe('none')
    expect(params.get('session')).toBe(UUID_A)
  })

  it('omits empty values', () => {
    expect(serverLogFilterToParams({}).toString()).toBe('')
    expect(serverLogFilterToParams({ kind: [], q: '', method: '', range: undefined }).toString()).toBe('')
  })

  it('writes a range and drops from and to', () => {
    const params = serverLogFilterToParams({ range: '7d', from: '2026-12-13T10:00:00Z', to: '2026-12-13T11:00:00Z' })
    expect(params.toString()).toBe('range=7d')
  })
})

describe('mergeServerLogParams', () => {
  it('keeps tab and replaces only its own keys', () => {
    const current = new URLSearchParams('tab=logs&kind=api&entry=x')
    expect(mergeServerLogParams(current, { outcome: 'error' }).toString()).toBe('tab=logs&outcome=error')
  })

  it('with an empty filter clears every owned key and keeps the tab, as a tab switch needs', () => {
    const current = new URLSearchParams([['tab', 'logs'], ...SERVER_LOG_PARAM_KEYS.map((key): [string, string] => [key, 'x'])])
    const next = mergeServerLogParams(current, {})
    expect(next.toString()).toBe('tab=logs')
    next.set('tab', 'members')
    expect(next.toString()).toBe('tab=members')
  })

  it('keeps both bounds when a patch sets to earlier than the existing from', () => {
    const current = new URLSearchParams('tab=logs&from=2026-12-13T10:00:00Z&to=2026-12-13T12:00:00Z&kind=api')
    const merged = mergeServerLogParams(current, { ...serverLogFilterFromParams(current), to: '2026-12-13T09:00:00.000Z' })
    expect(merged.get('from')).toBe('2026-12-13T10:00:00Z')
    expect(merged.get('to')).toBe('2026-12-13T09:00:00.000Z')
    expect(merged.get('kind')).toBe('api')
    // The next edit starts from both values, so the other bound is not lost.
    const next = mergeServerLogParams(merged, { ...serverLogFilterFromParams(merged), kind: undefined })
    expect(next.get('from')).toBe('2026-12-13T10:00:00Z')
    expect(next.get('to')).toBe('2026-12-13T09:00:00.000Z')
  })

  it('does not change the params it was given', () => {
    const current = new URLSearchParams('tab=logs&kind=api')
    mergeServerLogParams(current, {})
    expect(current.toString()).toBe('tab=logs&kind=api')
  })
})

describe('serverLogApiParams', () => {
  const now = new Date('2026-12-13T14:00:00Z')
  const system = { kind: 'system' } as const

  it('turns a range into from and to', () => {
    const params = serverLogApiParams({ range: '1h' }, system, now)
    expect(params.from).toBe('2026-12-13T13:00:00.000Z')
    expect(params).not.toHaveProperty('to')
    expect(serverLogApiParams({ range: '15m' }, system, now).from).toBe('2026-12-13T13:45:00.000Z')
    expect(serverLogApiParams({ range: '24h' }, system, now).from).toBe('2026-12-12T14:00:00.000Z')
    expect(serverLogApiParams({ range: '7d' }, system, now).from).toBe('2026-12-06T14:00:00.000Z')
  })

  it('leaves out both bounds when from is after to, comparing instants', () => {
    expect(serverLogApiParams({ from: '2026-12-13T11:00:01Z', to: '2026-12-13T11:00:00Z' }, system, now)).toEqual({})
    // 12:00+02:00 is 10:00Z, so this from is before the to even though the text sorts after it.
    const sameDay = { from: '2026-12-13T12:00:00+02:00', to: '2026-12-13T10:30:00Z' }
    expect(serverLogApiParams(sameDay, system, now)).toEqual(sameDay)
    expect(serverLogApiParams({ from: '2026-12-13T10:00:00.5Z', to: '2026-12-13T10:00:00.25Z' }, system, now)).toEqual({})
    // The year the custom range input shows while a year is being typed.
    expect(serverLogApiParams({ from: '2026-12-13T10:00:00.000Z', to: '0002-12-13T10:00:00.000Z' }, system, now)).toEqual({})
  })

  it('keeps equal bounds and a lone bound, and still sends the other filters when the pair is dropped', () => {
    const equal = { from: '2026-12-13T10:00:00Z', to: '2026-12-13T12:00:00+02:00' }
    expect(serverLogApiParams(equal, system, now)).toEqual(equal)
    expect(serverLogApiParams({ from: '2026-12-13T10:00:00Z' }, system, now)).toEqual({ from: '2026-12-13T10:00:00Z' })
    expect(serverLogApiParams({ to: '2026-12-13T10:00:00Z' }, system, now)).toEqual({ to: '2026-12-13T10:00:00Z' })
    expect(serverLogApiParams({ from: '2026-12-13T11:00:00Z', to: '2026-12-13T10:00:00Z', kind: ['api'] }, system, now)).toEqual({ kind: 'api' })
  })

  it('passes an absolute from and to through', () => {
    const params = serverLogApiParams({ from: '2026-12-13T10:00:00Z', to: '2026-12-13T11:00:00Z' }, system, now)
    expect(params).toEqual({ from: '2026-12-13T10:00:00Z', to: '2026-12-13T11:00:00Z' })
  })

  it('renames keys for the API', () => {
    const params = serverLogApiParams(fullRangeFilter, system, now)
    expect(params).toEqual({
      from: '2026-12-12T14:00:00.000Z',
      kind: 'api,task',
      actor_type: 'user,agent_session',
      status_class: '4xx,5xx',
      method: 'PATCH',
      outcome: 'error',
      q: 'items',
      request_id: 'req-123',
      item: 'PROJ-23',
      session_id: UUID_A,
      user: UUID_B,
      key_id: UUID_C,
      namespace: 'acme',
    })
  })

  it('drops the namespace for a namespace scope', () => {
    const params = serverLogApiParams({ namespace: 'acme', kind: ['api'] }, { kind: 'namespace', slug: 'acme' }, now)
    expect(params).toEqual({ kind: 'api' })
  })

  it('is empty for an empty filter', () => {
    expect(serverLogApiParams({}, system, now)).toEqual({})
  })
})

describe('parseRetentionDays / parseRetentionMB', () => {
  it.each(['', ' ', '0', '3651', '2.5', '-1', 'abc'])('refuses days %j', (text) => {
    expect(parseRetentionDays(text)).toBeNull()
  })
  it.each(['15', '1048577', '1e3'])('refuses MB %j', (text) => {
    expect(parseRetentionMB(text)).toBeNull()
  })
  it.each(['+5', '1e3', '0x10', '１０'])('refuses days that are not plain digits %j', (text) => {
    expect(parseRetentionDays(text)).toBeNull()
  })
  it('accepts the bounds', () => {
    expect(parseRetentionDays('1')).toBe(1)
    expect(parseRetentionDays('3650')).toBe(3650)
    expect(parseRetentionMB('16')).toBe(16)
    expect(parseRetentionMB('1048576')).toBe(1048576)
  })
  it('accepts a number with surrounding whitespace', () => {
    expect(parseRetentionDays(' 30 ')).toBe(30)
    expect(parseRetentionMB('\t1024\n')).toBe(1024)
  })
  it('holds the server bounds', () => {
    expect([RETENTION_DAYS_MIN, RETENTION_DAYS_MAX, RETENTION_MB_MIN, RETENTION_MB_MAX]).toEqual([1, 3650, 16, 1048576])
  })
})

describe('formatLogDuration', () => {
  it('formats milliseconds, seconds and minutes', () => {
    expect(formatLogDuration(38)).toBe('38 ms')
    expect(formatLogDuration(1200)).toBe('1.2 s')
    expect(formatLogDuration(125000)).toBe('2 m 05 s')
  })
  it('rolls over at the unit boundaries', () => {
    expect(formatLogDuration(0)).toBe('0 ms')
    expect(formatLogDuration(999)).toBe('999 ms')
    expect(formatLogDuration(1000)).toBe('1.0 s')
    expect(formatLogDuration(59990)).toBe('1 m 00 s')
    expect(formatLogDuration(60000)).toBe('1 m 00 s')
  })
})

describe('formatLogBytes', () => {
  it('formats with a binary unit', () => {
    expect(formatLogBytes(921600)).toBe('900 KB')
    expect(formatLogBytes(432013312)).toBe('412 MB')
    expect(formatLogBytes(1395864371)).toBe('1.3 GB')
  })
  it('handles the small and the boundary cases', () => {
    expect(formatLogBytes(0)).toBe('0 B')
    expect(formatLogBytes(1023)).toBe('1023 B')
    expect(formatLogBytes(1024)).toBe('1 KB')
    expect(formatLogBytes(1048575)).toBe('1 MB')
  })
})

describe('logSummary', () => {
  const base: ServerLogEntry = {
    id: UUID_A,
    time: '2026-12-13T14:00:00Z',
    kind: 'api',
    source: 'api',
    name: '/api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}',
    method: 'PATCH',
    outcome: 'ok',
    duration_ms: 12,
    actor_type: 'user',
  }
  it('shows method and route for an API request', () => {
    expect(logSummary(base)).toBe('PATCH /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}')
  })
  it('shows the route alone when an API entry has no method', () => {
    expect(logSummary({ ...base, method: undefined })).toBe('/api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}')
  })
  it('shows the name for a task or an action', () => {
    expect(logSummary({ ...base, kind: 'task', source: 'worker', name: 'loom.close', method: undefined })).toBe('loom.close')
    expect(logSummary({ ...base, kind: 'action', name: 'transition.start_session', method: undefined })).toBe('transition.start_session')
  })
})

describe('chipValueLabel', () => {
  const entry: ServerLogEntry = {
    id: UUID_A,
    time: '2026-12-13T14:00:00Z',
    kind: 'api',
    source: 'api',
    name: '/api/v1/items',
    method: 'GET',
    outcome: 'ok',
    duration_ms: 12,
    actor_type: 'user',
    user_id: UUID_B,
    user_email: 'ada@example.com',
    key_id: UUID_C,
    key_name: 'deploy key',
    session_id: UUID_A,
    request_id: 'req-123',
    item_display_id: 'PROJ-23',
  }
  const other: ServerLogEntry = { ...entry, id: UUID_B, user_id: undefined, user_email: undefined, key_id: undefined, key_name: undefined }

  it('names a user by the email of a loaded entry with that ID', () => {
    expect(chipValueLabel('user', UUID_B, [other, entry])).toBe('ada@example.com')
  })
  it('names a key by the name of a loaded entry with that ID', () => {
    expect(chipValueLabel('key', UUID_C, [other, entry])).toBe('deploy key')
  })
  it('shows the raw value when no loaded entry has the ID, or the entry has no label', () => {
    expect(chipValueLabel('user', UUID_A, [entry])).toBe(UUID_A)
    expect(chipValueLabel('user', UUID_B, [])).toBe(UUID_B)
    expect(chipValueLabel('key', UUID_C, [{ ...entry, key_name: '' }])).toBe(UUID_C)
    expect(chipValueLabel('user', UUID_B, [{ ...entry, user_email: undefined }])).toBe(UUID_B)
  })
  it('does not read a user ID as a key ID, or the reverse', () => {
    expect(chipValueLabel('key', UUID_B, [entry])).toBe(UUID_B)
    expect(chipValueLabel('user', UUID_C, [entry])).toBe(UUID_C)
  })
  it('leaves the request, item and session chips as they are', () => {
    expect(chipValueLabel('request', 'req-123', [entry])).toBe('req-123')
    expect(chipValueLabel('item', 'PROJ-23', [entry])).toBe('PROJ-23')
    expect(chipValueLabel('session', UUID_A, [entry])).toBe(UUID_A)
  })
})

describe('logItemPath', () => {
  it('links an item of a namespace, and the default namespace as d', () => {
    expect(logItemPath({ namespace_slug: 'acme', item_display_id: 'PROJ-23' })).toBe('/acme/projects/PROJ/items/23')
    expect(logItemPath({ namespace_slug: 'default', item_display_id: 'TF-141' })).toBe('/d/projects/TF/items/141')
  })

  it('splits at the last dash, so a key may hold one', () => {
    expect(logItemPath({ namespace_slug: 'acme', item_display_id: 'A-B-7' })).toBe('/acme/projects/A-B/items/7')
  })

  it('gives no link without both parts, or for an ID that is not KEY-number', () => {
    expect(logItemPath({ item_display_id: 'PROJ-23' })).toBeUndefined()
    expect(logItemPath({ namespace_slug: 'acme' })).toBeUndefined()
    expect(logItemPath({ namespace_slug: 'acme', item_display_id: 'PROJ' })).toBeUndefined()
    expect(logItemPath({ namespace_slug: 'acme', item_display_id: '../x-1/../y' })).toBeUndefined()
  })
})

describe('datetime-local conversion', () => {
  it('round-trips a time through the local input value, to the minute', () => {
    const iso = '2026-12-13T10:30:00.000Z'
    expect(localInputToIso(isoToLocalInput(iso))).toBe(iso)
  })

  it('reads an input value as local time', () => {
    expect(localInputToIso('2026-12-13T10:30')).toBe(new Date(2026, 11, 13, 10, 30).toISOString())
    expect(isoToLocalInput(new Date(2026, 11, 13, 10, 30).toISOString())).toBe('2026-12-13T10:30')
  })

  it('makes a chosen "to" cover its whole minute, and leaves "from" at the start of it', () => {
    const start = new Date(2026, 11, 13, 14, 5).getTime()
    expect(localInputToIso('2026-12-13T14:05')).toBe(new Date(start).toISOString())
    expect(localInputToIso('2026-12-13T14:05', true)).toBe(new Date(start + 59_999).toISOString())
    // The input still shows the minute it was given, so reading the URL back changes nothing on screen.
    expect(isoToLocalInput(localInputToIso('2026-12-13T14:05', true))).toBe('2026-12-13T14:05')
    expect(isoToLocalInput(localInputToIso('2026-12-13T14:05'))).toBe('2026-12-13T14:05')
  })

  it('keeps the seconds of a value that has them, "to" included', () => {
    const at = new Date(2026, 11, 13, 14, 5, 30).toISOString()
    expect(localInputToIso('2026-12-13T14:05:30', true)).toBe(at)
    expect(localInputToIso('2026-12-13T14:05:30')).toBe(at)
  })

  it('does not alter a "to" that is already in the URL, with seconds or not', () => {
    for (const to of ['2026-12-13T14:05:42.000Z', '2026-12-13T14:05:00.000Z', '2026-12-13T14:05:59.999Z']) {
      const params = new URLSearchParams({ to })
      const filter = serverLogFilterFromParams(params)
      expect(filter.to).toBe(to)
      // Loading the page shows the minute and re-serialises the filter without touching the time.
      expect(serverLogFilterToParams(filter).get('to')).toBe(to)
      expect(isoToLocalInput(filter.to)).not.toBe('')
    }
  })

  it('gives nothing for an empty or invalid value', () => {
    expect(localInputToIso('')).toBeUndefined()
    expect(localInputToIso('', true)).toBeUndefined()
    expect(localInputToIso('nonsense', true)).toBeUndefined()
    expect(localInputToIso('nonsense')).toBeUndefined()
    expect(isoToLocalInput(undefined)).toBe('')
    expect(isoToLocalInput('nonsense')).toBe('')
  })
})

describe('logColumnLayout', () => {
  const all = ['time', 'kind', 'actor', 'what', 'result', 'took']
  const columns = (width: number | undefined, rem?: number) => logColumnLayout(width, rem).columns

  it('shows every column when the table is wide enough, and before it is measured', () => {
    expect(logColumnLayout(undefined)).toEqual({ columns: all, narrowTime: false })
    expect(columns(948)).toEqual(all)
    // 41rem fixed + 10rem for What = 51rem = 816px
    expect(columns(816)).toEqual(all)
  })

  it('drops Kind first, then Took, then Actor', () => {
    expect(columns(815)).toEqual(['time', 'actor', 'what', 'result', 'took'])
    expect(columns(736)).toEqual(['time', 'actor', 'what', 'result', 'took'])
    expect(columns(735)).toEqual(['time', 'actor', 'what', 'result'])
    expect(columns(640)).toEqual(['time', 'actor', 'what', 'result'])
    expect(columns(639)).toEqual(['time', 'what', 'result'])
    expect(columns(448)).toEqual(['time', 'what', 'result'])
  })

  it('narrows Time only when Time, What and Result do not fit', () => {
    expect(logColumnLayout(448).narrowTime).toBe(false)
    expect(logColumnLayout(447)).toEqual({ columns: ['time', 'what', 'result'], narrowTime: true })
    expect(logColumnLayout(352).narrowTime).toBe(true)
  })

  it('always keeps Time, What and Result', () => {
    expect(columns(200)).toEqual(['time', 'what', 'result'])
    expect(columns(0)).toEqual(['time', 'what', 'result'])
  })

  it('reads the rem from the given pixel size', () => {
    expect(columns(51 * 17.6, 17.6)).toEqual(all)
    expect(columns(51 * 17.6 - 1, 17.6)).not.toEqual(all)
  })
})

describe('shouldScrollToPanel', () => {
  const ready = { entryId: UUID_A, panelBeside: false, pending: false, now: 10_000 }

  it('scrolls for an entry that has not been scrolled to yet', () => {
    expect(shouldScrollToPanel({ ...ready, scrolled: undefined })).toBe(true)
    expect(shouldScrollToPanel({ ...ready, scrolled: { id: UUID_B, at: 1_000, moved: true } })).toBe(true)
  })

  it('scrolls again within 2 s of the first scroll while the user has not moved', () => {
    expect(shouldScrollToPanel({ ...ready, scrolled: { id: UUID_A, at: 8_500, moved: false } })).toBe(true)
    expect(shouldScrollToPanel({ ...ready, scrolled: { id: UUID_A, at: 8_000, moved: false } })).toBe(true)
  })

  it('stops after 2 s', () => {
    expect(shouldScrollToPanel({ ...ready, scrolled: { id: UUID_A, at: 7_999, moved: false } })).toBe(false)
  })

  it('stops once the user has moved, even inside the 2 s', () => {
    expect(shouldScrollToPanel({ ...ready, scrolled: { id: UUID_A, at: 9_900, moved: true } })).toBe(false)
  })

  it('does not scroll with no entry, beside the table, or while the list or entry is loading', () => {
    expect(shouldScrollToPanel({ ...ready, entryId: undefined, scrolled: undefined })).toBe(false)
    expect(shouldScrollToPanel({ ...ready, panelBeside: true, scrolled: undefined })).toBe(false)
    expect(shouldScrollToPanel({ ...ready, pending: true, scrolled: undefined })).toBe(false)
  })
})
