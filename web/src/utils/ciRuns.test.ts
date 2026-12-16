import { describe, it, expect } from 'vitest'
import { AxiosError, type AxiosResponse } from 'axios'
import {
  ciBackSearch,
  ciChangeStep,
  ciDurationSeconds,
  ciFilterFromParams,
  ciFilterToParams,
  ciJobDurationSeconds,
  ciJobsNoteKey,
  ciLogNoteKeys,
  ciPollStops,
  ciRunLabel,
  ciRunPath,
  ciStateLabelKey,
  ciSummaryPollMs,
  ciSyncLine,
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

describe('ciStateLabelKey', () => {
  it.each([
    ['running', null, 'ci.state.running'],
    ['succeeded', 'success', 'ci.state.succeeded'],
    ['failed', 'failure', 'ci.state.failed'],
    ['failed', 'timed_out', 'ci.state.timedOut'],
    ['failed', 'startup_failure', 'ci.state.startupFailure'],
    ['cancelled', 'cancelled', 'ci.state.cancelled'],
    ['other', 'skipped', 'ci.state.skipped'],
    ['other', 'neutral', 'ci.state.neutral'],
    ['other', 'action_required', 'ci.state.actionRequired'],
    ['other', 'stale', 'ci.state.stale'],
    ['other', null, 'ci.state.other'],
    ['other', 'something_new', 'ci.state.other'],
    ['something_new', null, 'ci.state.other'],
  ])('labels %s with conclusion %j as %s', (state, conclusion, key) => {
    expect(ciStateLabelKey(state, conclusion)).toBe(key)
  })
})

describe('ciSyncLine', () => {
  const repo = (id: string, over: Partial<CISyncLike> = {}) => ({ repository: { id, name: id }, ...sync(over) })
  it('reports the newest sync and no trouble when all is well', () => {
    const line = ciSyncLine([
      repo('a', { last_synced_at: '2026-12-10T10:00:00Z' }),
      repo('b', { last_synced_at: '2026-12-10T11:00:00Z' }),
    ])
    expect(line).toEqual({ lastSyncedAt: '2026-12-10T11:00:00Z', syncing: false, errors: [] })
  })
  it('is syncing while any repository is pending or syncing', () => {
    expect(ciSyncLine([repo('a'), repo('b', { status: 'pending' })]).syncing).toBe(true)
    expect(ciSyncLine([repo('a', { status: 'syncing' })]).syncing).toBe(true)
  })
  it('lists each failed repository with its error key, or null when it has none', () => {
    const a = repo('a', { status: 'error', error: 'repo_actions_forbidden' })
    const b = repo('b', { status: 'error', error: null })
    const line = ciSyncLine([a, repo('c'), b])
    expect(line.errors).toEqual([
      { repository: a.repository, key: 'errors.repo_actions_forbidden' },
      { repository: b.repository, key: null },
    ])
  })
  it('has nothing for no repositories', () => {
    expect(ciSyncLine([])).toEqual({ lastSyncedAt: null, syncing: false, errors: [] })
  })
})

describe('ciLogNoteKeys', () => {
  it('says nothing for a stored or absent log', () => {
    expect(ciLogNoteKeys({ state: 'stored', truncated: false })).toEqual([])
    expect(ciLogNoteKeys({ state: 'none', truncated: false })).toEqual([])
  })
  it.each([
    ['pending', 'ci.log.pending'],
    ['gone', 'ci.log.gone'],
    ['too_large', 'ci.log.tooLarge'],
    ['needs_credential', 'ci.log.needsCredential'],
  ] as const)('notes the %s state', (state, key) => {
    expect(ciLogNoteKeys({ state, truncated: false })).toEqual([key])
  })
  it('notes dropped lines, beside a state note too', () => {
    expect(ciLogNoteKeys({ state: 'stored', truncated: true })).toEqual(['ci.log.truncated'])
    expect(ciLogNoteKeys({ state: 'gone', truncated: true })).toEqual(['ci.log.gone', 'ci.log.truncated'])
  })
})

describe('ciJobDurationSeconds', () => {
  const now = Date.parse('2026-12-10T10:10:00Z')
  it('measures a finished job or step from its start to its completion', () => {
    expect(ciJobDurationSeconds({ started_at: '2026-12-10T10:00:00Z', completed_at: '2026-12-10T10:00:41Z', state: 'failed' }, now)).toBe(41)
  })
  it('measures a running one from its start to now', () => {
    expect(ciJobDurationSeconds({ started_at: '2026-12-10T10:09:00Z', completed_at: null, state: 'running' }, now)).toBe(60)
  })
  it('is null without a start, or finished without a completion, or with an unparseable date', () => {
    expect(ciJobDurationSeconds({ started_at: null, completed_at: null, state: 'running' }, now)).toBeNull()
    expect(ciJobDurationSeconds({ started_at: '2026-12-10T10:00:00Z', completed_at: null, state: 'other' }, now)).toBeNull()
    expect(ciJobDurationSeconds({ started_at: 'nope', completed_at: '2026-12-10T10:00:00Z', state: 'failed' }, now)).toBeNull()
  })
  it('is never negative', () => {
    expect(ciJobDurationSeconds({ started_at: '2026-12-10T10:20:00Z', completed_at: null, state: 'running' }, now)).toBe(0)
  })
})

describe('ciPollStops', () => {
  const status = (code: number) => new AxiosError('failed', 'ERR', undefined, undefined, { data: {}, status: code } as AxiosResponse)
  it('stops on a 403 or a 404, which a retry will not change', () => {
    expect(ciPollStops(status(403))).toBe(true)
    expect(ciPollStops(status(404))).toBe(true)
  })
  it('keeps polling through any other error, and with none', () => {
    expect(ciPollStops(status(500))).toBe(false)
    expect(ciPollStops(status(400))).toBe(false)
    expect(ciPollStops(new Error('network'))).toBe(false)
    expect(ciPollStops(null)).toBe(false)
  })
})

describe('ciChangeStep', () => {
  it('seeds on the first value without refreshing', () => {
    expect(ciChangeStep(null, 'k', 't1')).toEqual({ seen: { key: 'k', value: 't1' }, refresh: false })
    expect(ciChangeStep(null, 'k', null)).toEqual({ seen: { key: 'k', value: null }, refresh: false })
  })
  it('refreshes when the newest change moves under the same key', () => {
    expect(ciChangeStep({ key: 'k', value: 't1' }, 'k', 't2')).toEqual({ seen: { key: 'k', value: 't2' }, refresh: true })
    expect(ciChangeStep({ key: 'k', value: null }, 'k', 't1')).toEqual({ seen: { key: 'k', value: 't1' }, refresh: true })
  })
  it('does nothing when it has not moved', () => {
    expect(ciChangeStep({ key: 'k', value: 't1' }, 'k', 't1')).toEqual({ seen: { key: 'k', value: 't1' }, refresh: false })
  })
  it('seeds again without refreshing when the key changes (another scope or repository)', () => {
    expect(ciChangeStep({ key: 'k', value: 't1' }, 'other', 't9')).toEqual({ seen: { key: 'other', value: 't9' }, refresh: false })
  })
})

describe('ciJobsNoteKey', () => {
  it('says nothing once the jobs are read', () => {
    for (const state of ['running', 'failed', 'succeeded', 'cancelled', 'other']) {
      expect(ciJobsNoteKey({ jobs_read: true, state })).toBeNull()
    }
  })
  it('says the jobs are still to be copied for a running or failed run', () => {
    expect(ciJobsNoteKey({ jobs_read: false, state: 'running' })).toBe('ci.run.jobsPending')
    expect(ciJobsNoteKey({ jobs_read: false, state: 'failed' })).toBe('ci.run.jobsPending')
  })
  it('says the jobs are not copied for any other run', () => {
    for (const state of ['succeeded', 'cancelled', 'other']) {
      expect(ciJobsNoteKey({ jobs_read: false, state })).toBe('ci.run.jobsNotCopied')
    }
  })
})
