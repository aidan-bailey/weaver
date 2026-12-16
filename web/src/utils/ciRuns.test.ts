import { describe, it, expect } from 'vitest'
import { AxiosError, type AxiosResponse } from 'axios'
import {
  ciBackSearch,
  ciChangeStep,
  ciDurationSeconds,
  ciFilterFromParams,
  ciFilterToParams,
  ciDraftChanged,
  ciRunBranch,
  ciFormToSettings,
  ciGateRowSync,
  ciJobDurationSeconds,
  ciJobsNoteKey,
  ciLogNoteKeys,
  ciPollStops,
  ciRunLabel,
  ciRunPath,
  ciRunPollMs,
  ciStateLabelKey,
  ciSettingsError,
  ciSettingsToForm,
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
  sync: { status: 'ok', error: null, caught_up: true, anonymous: false, active: false, last_synced_at: null, changed_at: null, ...over },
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
  it('counts a repository read without a credential only while it is active, pending or syncing', () => {
    // Its next sync is an anonymous interval away, so owing jobs or a log is no reason to poll every 5 s.
    expect(ciSummaryPollMs([sync({ anonymous: true, caught_up: false })], true)).toBe(30000)
    expect(ciSummaryPollMs([sync({ anonymous: true, caught_up: false, active: true })], true)).toBe(5000)
    expect(ciSummaryPollMs([sync({ anonymous: true, caught_up: false, status: 'pending' })], true)).toBe(5000)
    expect(ciSummaryPollMs([sync({ anonymous: true, caught_up: false, status: 'syncing' })], true)).toBe(5000)
    expect(ciSummaryPollMs([sync({ anonymous: true, caught_up: false }), sync({ caught_up: false })], true)).toBe(5000)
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

describe('ciGateRowSync', () => {
  const newest = '2026-12-10T12:00:00Z'
  const at = (iso: string | null) => sync({ last_synced_at: iso }).sync

  it('says nothing for the newest sync, or one up to a minute behind it', () => {
    expect(ciGateRowSync(at(newest), newest)).toBeNull()
    expect(ciGateRowSync(at('2026-12-10T11:59:30Z'), newest)).toBeNull()
    expect(ciGateRowSync(at('2026-12-10T11:59:00Z'), newest)).toBeNull()
  })
  it('carries a sync more than a minute behind the newest', () => {
    expect(ciGateRowSync(at('2026-12-10T11:58:59Z'), newest)).toEqual({ syncedAt: '2026-12-10T11:58:59Z' })
    expect(ciGateRowSync(at('2026-12-10T11:32:00Z'), newest)).toEqual({ syncedAt: '2026-12-10T11:32:00Z' })
  })
  it('compares instants, not strings', () => {
    expect(ciGateRowSync(at('2026-12-10T13:59:30+02:00'), newest)).toBeNull()
    expect(ciGateRowSync(at('2026-12-10T13:30:00+02:00'), newest)).toEqual({ syncedAt: '2026-12-10T13:30:00+02:00' })
  })
  it('says a repository was never synced while another was', () => {
    expect(ciGateRowSync(at(null), newest)).toEqual({ syncedAt: null })
  })
  it('says nothing when no repository was synced, or a date does not parse', () => {
    expect(ciGateRowSync(at(null), null)).toBeNull()
    expect(ciGateRowSync(at('nonsense'), newest)).toBeNull()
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

describe('ciRunPollMs', () => {
  type PollJob = { state: string; log: { state: string } }
  const job = (state: string, log = 'none'): PollJob => ({ state, log: { state: log } })
  const run = (state: string, jobs_read: boolean, jobs: PollJob[] = []) => ({ state, jobs_read, jobs })

  it('polls every 5 s while the run is running', () => {
    expect(ciRunPollMs(run('running', false))).toBe(5000)
    expect(ciRunPollMs(run('running', true, [job('succeeded')]))).toBe(5000)
  })
  it('keeps polling a failed run until its jobs are copied', () => {
    expect(ciRunPollMs(run('failed', false))).toBe(5000)
  })
  it('keeps polling while a job is still shown running, whatever the run says', () => {
    expect(ciRunPollMs(run('failed', true, [job('failed', 'stored'), job('running')]))).toBe(5000)
    expect(ciRunPollMs(run('succeeded', true, [job('running')]))).toBe(5000)
  })
  it('keeps polling while a log is pending', () => {
    expect(ciRunPollMs(run('failed', true, [job('failed', 'pending')]))).toBe(5000)
  })
  it('stops once a failed run has its jobs and every log settled', () => {
    for (const log of ['stored', 'gone', 'too_large', 'needs_credential', 'none']) {
      expect(ciRunPollMs(run('failed', true, [job('failed', log), job('succeeded')]))).toBe(false)
    }
    expect(ciRunPollMs(run('failed', true, []))).toBe(false)
  })
  it('does not poll another finished run, copied or not', () => {
    for (const state of ['succeeded', 'cancelled', 'other']) {
      expect(ciRunPollMs(run(state, false))).toBe(false)
      expect(ciRunPollMs(run(state, true, [job(state)]))).toBe(false)
    }
  })
})

describe('ciSettingsToForm and ciFormToSettings', () => {
  const settings = { enabled: true, interval_seconds: 60, active_interval_seconds: 10, anon_interval_seconds: 1800 }

  it('shows the intervals in seconds and the anonymous one in minutes', () => {
    expect(ciSettingsToForm(settings)).toEqual({ enabled: true, interval: '60', activeInterval: '10', anonMinutes: '30' })
  })
  it('round-trips: 30 minutes is 1800 seconds', () => {
    expect(ciFormToSettings(ciSettingsToForm(settings))).toEqual(settings)
    expect(ciFormToSettings({ enabled: false, interval: '60', activeInterval: '10', anonMinutes: '30' })).toEqual({
      enabled: false,
      interval_seconds: 60,
      active_interval_seconds: 10,
      anon_interval_seconds: 1800,
    })
  })
  it('shows an anonymous interval that is not whole minutes as decimal minutes, as the issue sync card does', () => {
    expect(ciSettingsToForm({ ...settings, anon_interval_seconds: 90 }).anonMinutes).toBe('1.5')
    expect(ciSettingsToForm({ ...settings, anon_interval_seconds: 100 }).anonMinutes).toBe('1.67')
  })
  it('ignores spaces around a number', () => {
    expect(ciFormToSettings({ enabled: true, interval: ' 60 ', activeInterval: '10', anonMinutes: ' 5' })).toMatchObject({
      interval_seconds: 60,
      anon_interval_seconds: 300,
    })
  })
  it('returns null for a form with an error', () => {
    expect(ciFormToSettings({ enabled: true, interval: '', activeInterval: '10', anonMinutes: '30' })).toBeNull()
  })
  describe('with the server settings as the base', () => {
    const base = { enabled: true, interval_seconds: 60, active_interval_seconds: 10, anon_interval_seconds: 90 }

    it('sends the base anonymous seconds while the minutes field still shows what the base produced', () => {
      const form = { ...ciSettingsToForm(base), enabled: false }
      expect(form.anonMinutes).toBe('1.5')
      expect(ciFormToSettings(form, base)).toEqual({ ...base, enabled: false })
    })
    it('sends the base seconds when the same number of minutes is typed again, spaces and all', () => {
      expect(ciFormToSettings({ ...ciSettingsToForm(base), anonMinutes: ' 1.5 ' }, base)?.anon_interval_seconds).toBe(90)
    })
    it('converts a different number of minutes', () => {
      expect(ciFormToSettings({ ...ciSettingsToForm(base), anonMinutes: '3' }, base)?.anon_interval_seconds).toBe(180)
    })
    it('stores 120 s when 2 is typed over a stored 90 s, which the field shows as 1.5', () => {
      expect(ciFormToSettings({ ...ciSettingsToForm(base), anonMinutes: '2' }, base)?.anon_interval_seconds).toBe(120)
    })
    it('keeps 100 s while the untouched field still shows 1.67', () => {
      const hundred = { ...base, anon_interval_seconds: 100 }
      const form = { ...ciSettingsToForm(hundred), enabled: false }
      expect(form.anonMinutes).toBe('1.67')
      expect(ciFormToSettings(form, hundred)?.anon_interval_seconds).toBe(100)
    })
    it('converts typed decimal minutes to whole seconds', () => {
      expect(ciFormToSettings({ ...ciSettingsToForm(base), anonMinutes: '2.5' }, base)?.anon_interval_seconds).toBe(150)
      expect(ciFormToSettings({ ...ciSettingsToForm(base), anonMinutes: '1.23' }, base)?.anon_interval_seconds).toBe(74)
    })
    it('sends whole-minute base seconds unchanged', () => {
      const whole = { ...base, anon_interval_seconds: 1800 }
      expect(ciFormToSettings(ciSettingsToForm(whole), whole)?.anon_interval_seconds).toBe(1800)
    })
    it('converts the minutes when there is no base', () => {
      expect(ciFormToSettings(ciSettingsToForm(base))?.anon_interval_seconds).toBe(90)
    })
    it('still returns null for a form with an error', () => {
      expect(ciFormToSettings({ ...ciSettingsToForm(base), interval: '1' }, base)).toBeNull()
    })
  })
})

describe('ciRunBranch', () => {
  it('is the branch name', () => expect(ciRunBranch({ head_branch: 'feature/x' })).toBe('feature/x'))
  it.each([[null], [''], ['  ']])('is null for %j, so the Branch row is left out', (head_branch) => {
    expect(ciRunBranch({ head_branch })).toBeNull()
  })
})

describe('ciDraftChanged', () => {
  const server = { enabled: true, interval: '60', activeInterval: '10', anonMinutes: '30' }

  it('is false for an empty draft', () => expect(ciDraftChanged({}, server)).toBe(false))
  it('is false for a draft that holds the server values again', () => {
    expect(ciDraftChanged({ enabled: true, interval: '60' }, server)).toBe(false)
  })
  it('ignores a field the draft leaves undefined', () => expect(ciDraftChanged({ interval: undefined }, server)).toBe(false))
  it.each([
    [{ enabled: false }],
    [{ interval: '61' }],
    [{ activeInterval: '' }],
    [{ anonMinutes: '1.5' }],
  ])('is true for %j', (draft) => expect(ciDraftChanged(draft, server)).toBe(true))
})

describe('ciSettingsError', () => {
  const ok = { enabled: true, interval: '60', activeInterval: '10', anonMinutes: '30' }

  it('is null for a sound form, at every end of every range', () => {
    expect(ciSettingsError(ok)).toBeNull()
    expect(ciSettingsError({ ...ok, interval: '15', activeInterval: '5', anonMinutes: '1' })).toBeNull()
    expect(ciSettingsError({ ...ok, interval: '86400', activeInterval: '3600', anonMinutes: '1440' })).toBeNull()
  })
  it('refuses an interval outside 15 to 86400', () => {
    expect(ciSettingsError({ ...ok, interval: '14' })).toBe('interval')
    expect(ciSettingsError({ ...ok, interval: '86401' })).toBe('interval')
  })
  it('refuses an active interval outside 5 to 3600', () => {
    expect(ciSettingsError({ ...ok, activeInterval: '4' })).toBe('activeInterval')
    expect(ciSettingsError({ ...ok, interval: '86400', activeInterval: '3601' })).toBe('activeInterval')
  })
  it('refuses an anonymous interval outside 1 to 1440 minutes', () => {
    expect(ciSettingsError({ ...ok, anonMinutes: '0' })).toBe('anonInterval')
    expect(ciSettingsError({ ...ok, anonMinutes: '1441' })).toBe('anonInterval')
    expect(ciSettingsError({ ...ok, anonMinutes: '0.99' })).toBe('anonInterval')
    expect(ciSettingsError({ ...ok, anonMinutes: '1.234' })).toBe('anonInterval')
    expect(ciSettingsError({ ...ok, anonMinutes: '1.5' })).toBeNull()
  })
  it('refuses text that is not a whole number of digits', () => {
    for (const text of ['', ' ', '-5', '1.5', '1e2', 'abc', '０６０']) {
      expect(ciSettingsError({ ...ok, interval: text })).toBe('interval')
    }
  })
  it('refuses an active interval above the interval', () => {
    expect(ciSettingsError({ ...ok, interval: '30', activeInterval: '31' })).toBe('activeAboveInterval')
  })
  it('allows an active interval equal to the interval', () => {
    expect(ciSettingsError({ ...ok, interval: '30', activeInterval: '30' })).toBeNull()
  })
  it('reports a range error before the order', () => {
    expect(ciSettingsError({ ...ok, interval: '14', activeInterval: '20' })).toBe('interval')
  })
})
