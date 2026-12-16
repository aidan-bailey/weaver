import { describe, it, expect } from 'vitest'
import {
  ciBackSearch,
  ciDurationSeconds,
  ciFilterFromParams,
  ciFilterToParams,
  ciRunLabel,
  ciRunPath,
  ciSummaryPollMs,
  formatCIDuration,
  latestCIChange,
  latestCISync,
  parseCIRunRoute,
  shortSha,
  type CISyncLike,
} from './ciRuns'

const UUID = '0193b3a0-0000-7000-8000-000000000001'

describe('ciFilterFromParams and ciFilterToParams', () => {
  it('round-trips a filter, trimming the branch', () => {
    const filter = ciFilterFromParams(new URLSearchParams(`state=failed&branch=%20main%20&repository=${UUID}`))
    expect(filter).toEqual({ state: 'failed', branch: 'main', repository: UUID })
    expect(Object.fromEntries(ciFilterToParams(filter))).toEqual({ state: 'failed', branch: 'main', repository: UUID })
  })
  it('drops other, an unknown state and a repository that is not a UUID', () => {
    expect(ciFilterFromParams(new URLSearchParams('state=other'))).toEqual({})
    expect(ciFilterFromParams(new URLSearchParams('state=bogus'))).toEqual({})
    expect(ciFilterFromParams(new URLSearchParams('repository=x'))).toEqual({})
    expect(ciFilterFromParams(new URLSearchParams('branch=%20%20'))).toEqual({})
  })
  it('accepts each state the server filters on', () => {
    for (const state of ['running', 'failed', 'succeeded', 'cancelled'] as const) {
      expect(ciFilterFromParams(new URLSearchParams({ state }))).toEqual({ state })
    }
  })
  it('gives an empty query for an empty filter and omits empty values', () => {
    expect(ciFilterToParams({}).toString()).toBe('')
    expect(ciFilterToParams({ branch: '', repository: '' }).toString()).toBe('')
  })
})

describe('ciRunPath', () => {
  it('appends the repository and run to the base', () => {
    expect(ciRunPath('/personal/projects/ADEVT/ci', UUID, 41234567890)).toBe(`/personal/projects/ADEVT/ci/${UUID}/41234567890`)
  })
})

describe('parseCIRunRoute', () => {
  it('reads a UUID and a run ID past 32 bits', () => {
    expect(parseCIRunRoute(UUID, '41234567890')).toEqual({ repoId: UUID, runId: 41234567890 })
    expect(parseCIRunRoute(UUID, '9007199254740991')).toEqual({ repoId: UUID, runId: 9007199254740991 })
  })
  it.each(['0', '-1', '1.5', '1e3', 'abc', '9007199254740992', '', '+5', '007'])('rejects the run ID %j', (runId) => {
    expect(parseCIRunRoute(UUID, runId)).toBeNull()
  })
  it('rejects a missing part and a repository that is not a UUID', () => {
    expect(parseCIRunRoute(UUID, undefined)).toBeNull()
    expect(parseCIRunRoute(undefined, '5')).toBeNull()
    expect(parseCIRunRoute('x', '5')).toBeNull()
  })
})

describe('ciBackSearch', () => {
  it('returns a query string the list page left in router state', () => {
    expect(ciBackSearch('?state=failed')).toBe('?state=failed')
  })
  it.each([['state=failed'], ['?a#b'], [42], [{}], [null], [undefined], ['']])('returns an empty string for %j', (search) => {
    expect(ciBackSearch(search)).toBe('')
  })
})

const sync = (over: Partial<CISyncLike> = {}): { sync: CISyncLike } => ({
  sync: { status: 'ok', error: null, caught_up: true, active: false, last_synced_at: null, changed_at: null, ...over },
})

describe('ciSummaryPollMs', () => {
  it('polls every 5 s while a repository is active, pending, syncing or not caught up', () => {
    expect(ciSummaryPollMs([sync(), sync({ active: true })], true)).toBe(5000)
    expect(ciSummaryPollMs([sync({ status: 'pending' })], true)).toBe(5000)
    expect(ciSummaryPollMs([sync({ status: 'syncing' })], true)).toBe(5000)
    expect(ciSummaryPollMs([sync({ caught_up: false })], true)).toBe(5000)
  })
  it('does not treat a failing repository that is not caught up as a first sync', () => {
    expect(ciSummaryPollMs([sync({ status: 'error', error: 'rate_limited', caught_up: false })], true)).toBe(30000)
    expect(ciSummaryPollMs([sync({ error: 'rate_limited', caught_up: false })], true)).toBe(30000)
  })
  it('polls every 30 s otherwise, and for no repositories', () => {
    expect(ciSummaryPollMs([sync(), sync()], true)).toBe(30000)
    expect(ciSummaryPollMs([], true)).toBe(30000)
  })
  it('polls every 60 s whenever sync is off', () => {
    expect(ciSummaryPollMs([sync({ active: true }), sync({ status: 'syncing' })], false)).toBe(60000)
    expect(ciSummaryPollMs([], false)).toBe(60000)
  })
})

describe('latestCISync and latestCIChange', () => {
  const repos = [
    sync({ last_synced_at: '2026-12-10T10:00:00Z', changed_at: '2026-12-10T09:00:00Z' }),
    sync({ last_synced_at: '2026-12-10T12:00:00Z', changed_at: null }),
    sync({ last_synced_at: null, changed_at: '2026-12-10T11:00:00Z' }),
  ]
  it('returns the newest of each', () => {
    expect(latestCISync(repos)).toBe('2026-12-10T12:00:00Z')
    expect(latestCIChange(repos)).toBe('2026-12-10T11:00:00Z')
  })
  it('compares instants, not strings', () => {
    const offsets = [sync({ changed_at: '2026-12-10T10:00:00+02:00' }), sync({ changed_at: '2026-12-10T09:00:00Z' })]
    expect(latestCIChange(offsets)).toBe('2026-12-10T09:00:00Z')
  })
  it('returns null when none has a value', () => {
    expect(latestCISync([sync()])).toBeNull()
    expect(latestCIChange([sync()])).toBeNull()
    expect(latestCISync([])).toBeNull()
    expect(latestCIChange([])).toBeNull()
  })
})

describe('ciDurationSeconds', () => {
  const started = '2026-12-10T10:00:00Z'
  const now = Date.parse('2026-12-10T10:10:00Z')
  it('measures a finished run from its start to its last update', () => {
    expect(ciDurationSeconds({ started_at: started, updated_at: '2026-12-10T10:06:02Z', state: 'succeeded' }, now)).toBe(362)
  })
  it('measures a running run from its start to now', () => {
    expect(ciDurationSeconds({ started_at: started, updated_at: '2026-12-10T10:01:00Z', state: 'running' }, now)).toBe(600)
  })
  it('is null without a start or with an unparseable date', () => {
    expect(ciDurationSeconds({ started_at: null, updated_at: started, state: 'failed' }, now)).toBeNull()
    expect(ciDurationSeconds({ started_at: 'nope', updated_at: started, state: 'failed' }, now)).toBeNull()
    expect(ciDurationSeconds({ started_at: started, updated_at: 'nope', state: 'failed' }, now)).toBeNull()
  })
  it('is never negative', () => {
    expect(ciDurationSeconds({ started_at: '2026-12-10T10:20:00Z', updated_at: '2026-12-10T10:30:00Z', state: 'running' }, now)).toBe(0)
    expect(ciDurationSeconds({ started_at: '2026-12-10T10:20:00Z', updated_at: '2026-12-10T10:05:00Z', state: 'failed' }, now)).toBe(0)
  })
})

describe('formatCIDuration', () => {
  it.each([
    [null, ''],
    [0, '0s'],
    [41, '41s'],
    [60, '1m 00s'],
    [362, '6m 02s'],
    [3600, '1h 00m'],
    [3840, '1h 04m'],
  ])('formats %j as %j', (seconds, text) => {
    expect(formatCIDuration(seconds)).toBe(text)
  })
})

describe('ciRunLabel and shortSha', () => {
  it('labels a run by workflow name and number', () => {
    expect(ciRunLabel({ name: 'CI', run_number: 812 })).toBe('CI #812')
    expect(ciRunLabel({ name: '', run_number: 812 })).toBe('#812')
    expect(ciRunLabel({ name: '  ', run_number: 812 })).toBe('#812')
  })
  it('shortens a SHA to seven characters', () => {
    expect(shortSha('0123456789abcdef0123456789abcdef01234567')).toBe('0123456')
    expect(shortSha('abc')).toBe('abc')
  })
})
