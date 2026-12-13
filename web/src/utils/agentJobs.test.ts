import { describe, expect, it } from 'vitest'
import { AxiosError, type AxiosResponse } from 'axios'
import en from '@/i18n/en.json'
import type { Job, JobLog } from '@/api/loomTypes'
import { agentSessionQueryKey } from './agentSession'
import { namespacedKey } from './namespacedKey'
import {
  agentJobLogQueryKey,
  appendLog,
  atFollowEdge,
  drainAgain,
  elapsed,
  isLiveJob,
  jobEnd,
  jobGlyph,
  jobLine,
  jobStateText,
  jobTitle,
  jobTone,
  logAfter,
  logInterval,
  logStopped,
  shownJob,
  stateWord,
  type HeldLog,
} from './agentJobs'

const dict = en as Record<string, string>
const t = (key: string, params?: Record<string, string | number>): string =>
  dict[key].replace(/{{(\w+)}}/g, (_, n: string) => String(params?.[n]))

const NOW = Date.parse('2026-12-13T10:00:00Z')
const ago = (ms: number): string => new Date(NOW - ms).toISOString()
const SEC = 1000
const MIN = 60 * SEC

function job(over: Partial<Job> = {}): Job {
  return {
    id: 7, state: 'queued', description: '', command: 'make test', agent: '', submitted: '', started: '', ended: '',
    exit: null, failure: '', cancel_reason: '', waiting: '', parked: false, paused: false, pause_reclaimed: false,
    forced: false, control: '', control_error: '', ...over,
  }
}

function apiError(errorKey: string): AxiosError {
  const response = { status: 409, data: { error: { error_key: errorKey } } } as AxiosResponse
  return new AxiosError('failed', 'ERR_BAD_REQUEST', undefined, undefined, response)
}

describe('isLiveJob', () => {
  it('is true for held, queued and running only', () => {
    expect(['held', 'queued', 'running', 'done', 'failed', 'cancelled', 'lost', 'mystery'].map((state) => isLiveJob({ state }))).toEqual([
      true, true, true, false, false, false, false, false,
    ])
  })
})

describe('jobGlyph', () => {
  it('marks each state', () => {
    expect(jobGlyph(job({ state: 'running' }))).toBe('◐')
    expect(jobGlyph(job({ state: 'queued' }))).toBe('○')
    expect(jobGlyph(job({ state: 'held' }))).toBe('○')
    expect(jobGlyph(job({ state: 'cancelled' }))).toBe('⊘')
    expect(jobGlyph(job({ state: 'failed' }))).toBe('✗')
    expect(jobGlyph(job({ state: 'lost' }))).toBe('✗')
  })
  it('marks a done job by its exit code', () => {
    expect(jobGlyph(job({ state: 'done', exit: { code: 0 } }))).toBe('✓')
    expect(jobGlyph(job({ state: 'done', exit: { code: 1 } }))).toBe('✗')
    expect(jobGlyph(job({ state: 'done', exit: null }))).toBe('✗')
  })
  it('marks a state this build does not know with a neutral ?', () => {
    expect(jobGlyph(job({ state: 'mystery' }))).toBe('?')
  })
})

describe('jobTone', () => {
  it('tones a success and a failure apart, and an unknown state like a queued one', () => {
    const ok = jobTone(job({ state: 'done', exit: { code: 0 } }))
    const bad = jobTone(job({ state: 'done', exit: { code: 1 } }))
    expect(ok).not.toBe(bad)
    expect(ok).toContain('green')
    expect(bad).toContain('red')
    expect(jobTone(job({ state: 'mystery' }))).toBe(jobTone(job({ state: 'queued' })))
    expect(jobTone(job({ state: 'running' }))).toContain('indigo')
  })
})

describe('elapsed', () => {
  it('words a span as seconds, minutes or hours', () => {
    expect(elapsed(NOW - 45_000, NOW, t)).toBe('45s')
    expect(elapsed(NOW - 130_000, NOW, t)).toBe('2m 10s')
    expect(elapsed(NOW - 3_840_000, NOW, t)).toBe('1h 4m')
  })
  it('is empty for a start that did not parse and 0s for a negative span', () => {
    expect(elapsed(NaN, NOW, t)).toBe('')
    expect(elapsed(NOW + 5000, NOW, t)).toBe('0s')
  })
})

describe('stateWord', () => {
  it('words a known state and passes an unknown one through', () => {
    expect(stateWord('queued', t)).toBe('queued')
    expect(stateWord('mystery', t)).toBe('mystery')
  })
})

describe('jobEnd', () => {
  it('prefers the failure as sent, then the cancel reason, the signal, the exit code, the raw state', () => {
    expect(jobEnd(job({ failure: 'no such file', cancel_reason: 'superseded', exit: { code: 2 } }), t)).toBe('no such file')
    expect(jobEnd(job({ cancel_reason: 'superseded', exit: { code: 2 } }), t)).toBe('cancelled: superseded')
    expect(jobEnd(job({ exit: { code: -1, signal: 'SIGKILL' } }), t)).toBe('SIGKILL')
    expect(jobEnd(job({ exit: { code: 2 } }), t)).toBe('exit 2')
    expect(jobEnd(job({ state: 'mystery' }), t)).toBe('mystery')
  })
})

describe('jobStateText', () => {
  const running = job({ state: 'running', started: ago(72 * SEC) })
  it('words a running job by how long it has run', () => {
    expect(jobStateText(running, NOW, t, 'en')).toBe('running · 1m 12s')
  })
  it('adds a pause and a force', () => {
    expect(jobStateText({ ...running, paused: true, pause_reclaimed: true, forced: true }, NOW, t, 'en')).toBe(
      'running · 1m 12s · paused · forced',
    )
    expect(jobStateText({ ...running, paused: true, pause_reclaimed: false }, NOW, t, 'en')).toBe('running · 1m 12s · paused, CPU only')
  })
  it('words a queued job by why it waits, with no duration when it never started', () => {
    expect(jobStateText(job({ state: 'queued', waiting: 'waiting for 4 GB', started: '' }), NOW, t, 'en')).toBe('queued · waiting for 4 GB')
    expect(jobStateText(job({ state: 'held' }), NOW, t, 'en')).toBe('held')
  })
  it('words a done job by how it ended, how long it ran and how long ago', () => {
    const done = job({ state: 'done', exit: { code: 0 }, started: ago(3 * MIN), ended: ago(MIN) })
    expect(jobStateText(done, NOW, t, 'en')).toBe('exit 0 · ran 2m 0s · 1 minute ago')
    expect(jobStateText({ ...done, started: '' }, NOW, t, 'en')).toBe('exit 0 · 1 minute ago')
  })
})

describe('jobLine', () => {
  it('words a running job by how long it has run', () => {
    expect(jobLine(job({ state: 'running', started: ago(72 * SEC) }), NOW, t, 'en')).toBe('job 7 · 1m 12s')
  })
  it('words a queued job by why it waits', () => {
    expect(jobLine(job({ state: 'queued', waiting: 'waiting for 4 GB' }), NOW, t, 'en')).toBe('job 7 · queued · waiting for 4 GB')
  })
  it('words a finished job by how and when it ended', () => {
    expect(jobLine(job({ state: 'done', exit: { code: 1 }, ended: ago(MIN) }), NOW, t, 'en')).toBe('job 7 · exit 1 · 1 minute ago')
  })
  it('reads the raw word of an unknown state', () => {
    expect(jobLine(job({ state: 'mystery' }), NOW, t, 'en')).toBe('job 7 · mystery')
  })
})

describe('jobTitle', () => {
  it('is the description, else the command in mono', () => {
    expect(jobTitle(job({ description: 'run the tests' }))).toEqual({ text: 'run the tests', mono: false })
    expect(jobTitle(job({ description: '' }))).toEqual({ text: 'make test', mono: true })
  })
})

describe('appendLog', () => {
  const page = (over: Partial<JobLog>): JobLog => ({ text: '', start: 0, end: 0, cut: false, reset: false, ...over })

  it('turns a first page into the held log', () => {
    expect(appendLog(undefined, page({ text: 'abc', end: 3, cut: true }))).toEqual({ text: 'abc', end: 3, cut: true })
  })
  it('appends a page, taking its end and keeping the held cut', () => {
    expect(appendLog({ text: 'abc', end: 3, cut: true }, page({ text: 'def', end: 6, cut: false }))).toEqual({
      text: 'abcdef', end: 6, cut: true,
    })
  })
  it('replaces the held log by a reset page, taking its cut', () => {
    expect(appendLog({ text: 'abc', end: 3, cut: true }, page({ text: 'xyz', end: 9, cut: false, reset: true }))).toEqual({
      text: 'xyz', end: 9, cut: false,
    })
  })
  it('trims at the first line break at or after length - max, and marks the log cut', () => {
    expect(appendLog({ text: 'cccc\ndddd\n', end: 10, cut: false }, page({ text: 'aaaa\nbbbb\n', end: 20 }), 12)).toEqual({
      text: 'aaaa\nbbbb\n', end: 20, cut: true,
    })
    expect(appendLog({ text: 'cccc\ndddd\n', end: 10, cut: false }, page({ text: 'aaaa\nbbbb\n', end: 20 }), 10).text).toBe('bbbb\n')
  })
  it('cuts a text with no line break max characters from the end', () => {
    const held = appendLog({ text: 'abcdefgh', end: 8, cut: false }, page({ text: 'ijkl', end: 12 }), 5)
    expect(held).toEqual({ text: 'hijkl', end: 12, cut: true })
  })
  it('leaves a log within the limit alone', () => {
    expect(appendLog({ text: 'ab', end: 2, cut: false }, page({ text: 'c', end: 3 }), 3)).toEqual({ text: 'abc', end: 3, cut: false })
  })
  it('keeps a multi-byte character once, since the end is the page offset and never a length', () => {
    const first = appendLog(undefined, page({ text: 'ok ✓', end: 6 }))
    const next = appendLog(first, page({ text: '\nmore', start: 6, end: 11 }))
    expect(next).toEqual({ text: 'ok ✓\nmore', end: 11, cut: false })
    expect(logAfter(next)).toBe('11')
  })
})

describe('logAfter', () => {
  it('is the held end as a string, undefined with no log', () => {
    expect(logAfter(undefined)).toBeUndefined()
    expect(logAfter({ text: 'x', end: 1234, cut: false })).toBe('1234')
  })
})

describe('logStopped', () => {
  it('is true for loom no longer holding the log or not serving logs', () => {
    expect(logStopped(apiError('agent_job_log_gone'))).toBe(true)
    expect(logStopped(apiError('agent_job_log_unavailable'))).toBe(true)
  })
  it('is false for any other failure', () => {
    expect(logStopped(apiError('loom_unreachable'))).toBe(false)
    expect(logStopped(new Error('boom'))).toBe(false)
    expect(logStopped(null)).toBe(false)
  })
})

describe('logInterval', () => {
  it('polls every 2 s while live, through an unreachable loom', () => {
    expect(logInterval(true, null)).toBe(2000)
    expect(logInterval(true, apiError('loom_unreachable'))).toBe(2000)
  })
  it('stops when the job is not live or the log is stopped', () => {
    expect(logInterval(false, null)).toBe(false)
    expect(logInterval(true, apiError('agent_job_log_gone'))).toBe(false)
  })
})

describe('drainAgain', () => {
  const at = (end: number): HeldLog => ({ text: '', end, cut: false })
  it('reads again while a read moved the end', () => {
    expect(drainAgain(at(10), at(20))).toBe(true)
    expect(drainAgain(undefined, at(20))).toBe(true)
  })
  it('stops at a read that brought nothing', () => {
    expect(drainAgain(at(10), at(10))).toBe(false)
    expect(drainAgain(at(10), undefined)).toBe(false)
    expect(drainAgain(undefined, undefined)).toBe(false)
  })
})

describe('shownJob', () => {
  const jobs = [job({ id: 9, state: 'running' }), job({ id: 8, state: 'queued' }), job({ id: 5, state: 'done' })]
  it('shows a listed pick', () => {
    expect(shownJob(jobs, 5, 9, null)).toBe(5)
  })
  it('falls back to the focus when the pick is no longer listed, or with none', () => {
    expect(shownJob(jobs, 123, 9, null)).toBe(9)
    expect(shownJob(jobs, null, 9, null)).toBe(9)
  })
  it('stays on the job shown last once no job runs', () => {
    expect(shownJob(jobs, null, 0, 5)).toBe(5)
  })
  it('shows the first job with no pick, focus or last', () => {
    expect(shownJob(jobs, null, 0, null)).toBe(9)
    expect(shownJob(jobs, null, undefined, null)).toBe(9)
  })
  it('skips a focus or a last the list dropped', () => {
    expect(shownJob(jobs, null, 77, 5)).toBe(5)
    expect(shownJob(jobs, null, 77, null)).toBe(9)
    expect(shownJob(jobs, null, 0, 66)).toBe(9)
  })
  it('shows none with no jobs', () => {
    expect(shownJob([], 5, 9, 5)).toBeNull()
  })
})

describe('atFollowEdge', () => {
  it('is true within the follow margin of the bottom', () => {
    expect(atFollowEdge(900, 50, 1000)).toBe(false)
    expect(atFollowEdge(0, 960, 1000)).toBe(true)
    expect(atFollowEdge(0, 959, 1000)).toBe(false)
    expect(atFollowEdge(0, 1000, 1000)).toBe(true)
  })
})

describe('agentJobLogQueryKey', () => {
  it('is rooted outside the session view key, so a session refetch never touches it', () => {
    const key = agentJobLogQueryKey('P', 3, 216)
    expect(key[0]).toBe('agent-job-log')
    expect(key[0]).not.toBe(agentSessionQueryKey('P', 3)[0])
    expect(key).toEqual(['agent-job-log', 'P', 3, 216])
  })
  it('widens with a namespace like namespacedKey', () => {
    expect(agentJobLogQueryKey('P', 3, 216, 'other')).toEqual(namespacedKey(['agent-job-log', 'P', 3, 216], 'other'))
  })
})
