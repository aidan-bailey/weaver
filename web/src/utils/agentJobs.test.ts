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
  clockTickMs,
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
  readAgain,
  shownJob,
  stateWord,
  type HeldLog,
  LOG_PAGE_BYTES,
  MAX_CATCHUP_PAGES,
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

describe('a job that ended just after the clock was read', () => {
  // The clock ticks every second or five, so a job can end after the `now` a list was drawn with.
  const justEnded = job({ state: 'done', exit: { code: 0 }, ended: new Date(NOW + 3 * SEC).toISOString() })
  it('reads as now in the line, not in the future', () => {
    expect(jobLine(justEnded, NOW, t, 'en')).toBe('job 7 · exit 0 · now')
  })
  it('reads as now in the facts line', () => {
    expect(jobStateText(justEnded, NOW, t, 'en')).toBe('exit 0 · now')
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
  const held = (over: Partial<HeldLog>): HeldLog => ({ text: '', end: 0, cut: false, fullPages: 0, ...over })

  it('turns a first page into the held log', () => {
    expect(appendLog(undefined, page({ text: 'abc', end: 3, cut: true }))).toEqual({ text: 'abc', end: 3, cut: true, fullPages: 0 })
  })
  it('appends a page, taking its end and keeping the held cut', () => {
    expect(appendLog(held({ text: 'abc', end: 3, cut: true }), page({ text: 'def', start: 3, end: 6, cut: false }))).toEqual({
      text: 'abcdef', end: 6, cut: true, fullPages: 0,
    })
  })
  it('replaces the held log by a reset page, taking its cut', () => {
    expect(appendLog(held({ text: 'abc', end: 3, cut: true }), page({ text: 'xyz', end: 9, cut: false, reset: true }))).toEqual({
      text: 'xyz', end: 9, cut: false, fullPages: 0,
    })
  })
  it('trims at the first line break at or after length - max, and marks the log cut', () => {
    expect(appendLog(held({ text: 'cccc\ndddd\n', end: 10 }), page({ text: 'aaaa\nbbbb\n', start: 10, end: 20 }), 12)).toEqual({
      text: 'aaaa\nbbbb\n', end: 20, cut: true, fullPages: 0,
    })
    expect(appendLog(held({ text: 'cccc\ndddd\n', end: 10 }), page({ text: 'aaaa\nbbbb\n', start: 10, end: 20 }), 10).text).toBe('bbbb\n')
  })
  it('cuts a text with no line break max characters from the end', () => {
    const next = appendLog(held({ text: 'abcdefgh', end: 8 }), page({ text: 'ijkl', start: 8, end: 12 }), 5)
    expect(next).toEqual({ text: 'hijkl', end: 12, cut: true, fullPages: 0 })
  })
  it('leaves a log within the limit alone', () => {
    expect(appendLog(held({ text: 'ab', end: 2 }), page({ text: 'c', start: 2, end: 3 }), 3)).toEqual({ text: 'abc', end: 3, cut: false, fullPages: 0 })
  })
  it('keeps a multi-byte character once, since the end is the page offset and never a length', () => {
    const first = appendLog(undefined, page({ text: 'ok ✓', end: 6 }))
    const next = appendLog(first, page({ text: '\nmore', start: 6, end: 11 }))
    expect(next).toEqual({ text: 'ok ✓\nmore', end: 11, cut: false, fullPages: 0 })
    expect(logAfter(next)).toBe('11')
  })

  describe('full pages', () => {
    const full = (start: number, over: Partial<JobLog> = {}): JobLog => page({ text: 'x', start, end: start + LOG_PAGE_BYTES, ...over })

    it('counts the full pages taken in a row', () => {
      const one = appendLog(held({ end: 100 }), full(100))
      expect(one.fullPages).toBe(1)
      expect(appendLog(one, full(one.end)).fullPages).toBe(2)
    })
    it('is full at exactly LOG_PAGE_BYTES bytes, and not a byte short of it', () => {
      expect(appendLog(held({}), page({ start: 0, end: LOG_PAGE_BYTES })).fullPages).toBe(1)
      expect(appendLog(held({}), page({ start: 0, end: LOG_PAGE_BYTES - 1 })).fullPages).toBe(0)
    })
    it('resets the count at a page that is not full', () => {
      expect(appendLog(held({ end: 100, fullPages: 3 }), page({ text: 'y', start: 100, end: 101 })).fullPages).toBe(0)
    })
    it('restarts the count at 0 at a reset page or a first page, full or not: the page is the tail, with nothing newer behind it', () => {
      expect(appendLog(held({ end: 100, fullPages: 3 }), full(500, { reset: true })).fullPages).toBe(0)
      expect(appendLog(held({ end: 100, fullPages: 3 }), page({ text: 'y', start: 0, end: 5, reset: true })).fullPages).toBe(0)
      expect(appendLog(undefined, full(0)).fullPages).toBe(0)
    })
    it('leaves a live job to its poll after a full reset page', () => {
      const before = held({ text: 'old\n', end: 100, fullPages: 2 })
      const next = appendLog(before, full(500, { reset: true }))
      expect(readAgain(before, next, true)).toBe(false)
      expect(logAfter(next)).toBe(String(next.end))
    })
    it('replaces the held log by the tail page read after MAX_CATCHUP_PAGES full pages, marking it cut', () => {
      const behind = held({ text: 'old\n', end: 1000, fullPages: MAX_CATCHUP_PAGES })
      expect(appendLog(behind, page({ text: 'tail', start: 5000, end: 5004 }))).toEqual({ text: 'tail', end: 5004, cut: true, fullPages: 0 })
      expect(appendLog(behind, full(9000)).fullPages).toBe(0)
    })
    it('leaves a live job to its poll after a full tail page', () => {
      const behind = held({ text: 'old\n', end: 1000, fullPages: MAX_CATCHUP_PAGES })
      const next = appendLog(behind, full(9000))
      expect(readAgain(behind, next, true)).toBe(false)
      expect(logAfter(next)).toBe(String(next.end))
    })
    it('still appends after one page fewer than MAX_CATCHUP_PAGES', () => {
      const behind = held({ text: 'old\n', end: 1000, fullPages: MAX_CATCHUP_PAGES - 1 })
      expect(appendLog(behind, page({ text: 'more', start: 1000, end: 1004 })).text).toBe('old\nmore')
    })
  })
})

describe('logAfter', () => {
  it('is the held end as a string, undefined with no log', () => {
    expect(logAfter(undefined)).toBeUndefined()
    expect(logAfter({ text: 'x', end: 1234, cut: false, fullPages: 0 })).toBe('1234')
  })
  it('reads on from the held end until MAX_CATCHUP_PAGES full pages in a row, then asks for the tail', () => {
    expect(logAfter({ text: 'x', end: 1234, cut: false, fullPages: MAX_CATCHUP_PAGES - 1 })).toBe('1234')
    expect(logAfter({ text: 'x', end: 1234, cut: false, fullPages: MAX_CATCHUP_PAGES })).toBeUndefined()
  })
  it('never appends the page a tail read brings: whenever the read has no after, the page replaces the log', () => {
    for (let fullPages = 0; fullPages <= MAX_CATCHUP_PAGES + 1; fullPages++) {
      const before: HeldLog = { text: 'old', end: 3, cut: false, fullPages }
      const next = appendLog(before, { text: 'new', start: 100, end: 103, cut: false, reset: false })
      expect(next.text).toBe(logAfter(before) === undefined ? 'new' : 'oldnew')
    }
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

describe('readAgain', () => {
  const at = (end: number, fullPages = 0): HeldLog => ({ text: '', end, cut: false, fullPages })
  it('drains an ended job while a read moves the end', () => {
    expect(readAgain(at(10), at(20), false)).toBe(true)
    expect(readAgain(undefined, at(20), false)).toBe(true)
  })
  it('stops draining at a read that brought nothing, or with no log', () => {
    expect(readAgain(at(10), at(10), false)).toBe(false)
    expect(readAgain(at(10), undefined, false)).toBe(false)
    expect(readAgain(undefined, undefined, false)).toBe(false)
  })
  it('catches up at once after a full page, live or not', () => {
    expect(readAgain(at(10), at(10 + LOG_PAGE_BYTES, 1), true)).toBe(true)
    expect(readAgain(undefined, at(LOG_PAGE_BYTES, 1), true)).toBe(true)
    expect(readAgain(at(10), at(10 + LOG_PAGE_BYTES, 1), false)).toBe(true)
  })
  it('leaves a live job to its poll after a page that was not full', () => {
    expect(readAgain(at(10), at(20), true)).toBe(false)
  })
  it('does not read again when nothing new landed, whatever the count', () => {
    expect(readAgain(at(10, 3), at(10, 3), true)).toBe(false)
    expect(readAgain(at(10, 3), undefined, true)).toBe(false)
  })
})

describe('clockTickMs', () => {
  it('ticks every second while a job runs, every 5 s otherwise', () => {
    expect(clockTickMs(true)).toBe(1000)
    expect(clockTickMs(false)).toBe(5000)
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
