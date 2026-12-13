// Ported in part from loom internal/web/ui/src/session/jobs.ts and panels/job/JobBody.tsx @ 98abe3b7.
import type { Job, JobLog } from '@/api/loomTypes'
import { getErrorKey } from '@/utils/apiError'
import { namespacedKey } from '@/utils/namespacedKey'
import { relativeTime } from '@/utils/relativeTime'

/**
 * Helpers for the Agents workspace's Jobs view: how a loom job is worded, which job shows, and how its log is held and
 * followed. They are client-free: types come from `@/api/loomTypes`, never `@/api/client`, so a test can import them
 * without a network layer. Wording goes through a passed-in `t` (the component's own), never a module-level one.
 * Every text loom sends (failure, cancel_reason, waiting, agent, command, description) is free text, drawn as text only.
 */

/** The shape of i18next's `t` these helpers need. */
export type Translate = (key: string, params?: Record<string, string | number>) => string

/** isLiveJob says whether a job has yet to end: held, queued or running. */
export function isLiveJob(job: Pick<Job, 'state'>): boolean {
  return job.state === 'held' || job.state === 'queued' || job.state === 'running'
}

/** jobGlyph is the mark of a job's state; a state this build does not know gets a neutral "?", never a success or a failure. */
export function jobGlyph(job: Job): string {
  switch (job.state) {
    case 'running':
      return '◐'
    case 'queued':
    case 'held':
      return '○'
    case 'cancelled':
      return '⊘'
    case 'done':
      return job.exit !== null && job.exit.code === 0 ? '✓' : '✗'
    case 'failed':
    case 'lost':
      return '✗'
    default:
      return '?'
  }
}

/** jobTone is the Tailwind class of a job's glyph, chosen through the glyph so a done job follows its exit code. */
export function jobTone(job: Job): string {
  switch (jobGlyph(job)) {
    case '◐':
      return 'text-indigo-600 dark:text-indigo-400'
    case '✓':
      return 'text-green-600 dark:text-green-400'
    case '✗':
      return 'text-red-600 dark:text-red-400'
    default:
      return 'text-gray-500 dark:text-gray-400'
  }
}

/** elapsed words the span between two times (epoch ms): "45s", "2m 10s", "1h 4m"; '' for a start that did not parse. */
export function elapsed(from: number, to: number, t: Translate): string {
  if (Number.isNaN(from)) return ''
  const secs = Math.max(0, Math.round((to - from) / 1000))
  if (secs < 60) return t('agentJobs.elapsed.seconds', { s: secs })
  const mins = Math.floor(secs / 60)
  if (mins < 60) return t('agentJobs.elapsed.minutes', { m: mins, s: secs % 60 })
  return t('agentJobs.elapsed.hours', { h: Math.floor(mins / 60), m: mins % 60 })
}

const KNOWN_STATES = new Set(['held', 'queued', 'running', 'done', 'failed', 'cancelled', 'lost'])

/** stateWord is a state's word; a state this build does not know shows its own word. */
export function stateWord(state: string, t: Translate): string {
  return KNOWN_STATES.has(state) ? t(`agentJobs.state.${state}`) : state
}

/** jobEnd is how a finished job ended: its failure as sent, its cancel reason, its signal or exit code, else its state's word. */
export function jobEnd(job: Job, t: Translate): string {
  if (job.failure !== '') return job.failure
  if (job.cancel_reason !== '') return t('agentJobs.cancelled', { reason: job.cancel_reason })
  if (job.exit !== null) {
    return job.exit.signal !== undefined && job.exit.signal !== '' ? job.exit.signal : t('agentJobs.exit', { code: job.exit.code })
  }
  return stateWord(job.state, t)
}

function joinParts(parts: string[]): string {
  return parts.filter((p) => p !== '').join(' · ')
}

/** How a finished job ended and, once it is known, how long ago; `ran` (how long it ran) goes between them when given. */
function endedParts(job: Job, now: number, t: Translate, language: string, ran = ''): string[] {
  return [jobEnd(job, t), ran, job.ended === '' ? '' : relativeTime(job.ended, now, language)]
}

function waitingParts(job: Job, t: Translate): string[] {
  return [stateWord(job.state, t), job.waiting]
}

/** jobStateText is the facts line after "job N · ": how long a job has run, why it waits, or how and when it ended. */
export function jobStateText(job: Job, now: number, t: Translate, language: string): string {
  if (job.state === 'running') {
    return joinParts([
      stateWord('running', t),
      elapsed(Date.parse(job.started), now, t),
      job.paused && job.pause_reclaimed ? t('agentJobs.paused') : '',
      job.paused && !job.pause_reclaimed ? t('agentJobs.pausedCpu') : '',
      job.forced ? t('agentJobs.forced') : '',
    ])
  }
  if (job.state === 'queued' || job.state === 'held') return joinParts(waitingParts(job, t))
  const ran = job.started !== '' && job.ended !== '' ? elapsed(Date.parse(job.started), Date.parse(job.ended), t) : ''
  return joinParts(endedParts(job, now, t, language, ran === '' ? '' : t('agentJobs.ran', { duration: ran })))
}

/** jobLine is a job's sub-line in the list: its id, then how long it has run, why it waits, or how and when it ended. */
export function jobLine(job: Job, now: number, t: Translate, language: string): string {
  const parts = [t('agentJobs.job', { id: job.id })]
  if (job.state === 'running') {
    parts.push(elapsed(Date.parse(job.started), now, t))
  } else if (job.state === 'queued' || job.state === 'held') {
    parts.push(...waitingParts(job, t))
  } else {
    parts.push(...endedParts(job, now, t, language))
  }
  return joinParts(parts)
}

/** jobTitle is what names a job: its description, else its command (drawn in mono). */
export function jobTitle(job: Job): { text: string; mono: boolean } {
  return job.description !== '' ? { text: job.description, mono: false } : { text: job.command, mono: true }
}

/** The log held for a job: its text, loom's byte offset to read on from, and whether its oldest text was dropped. */
export interface HeldLog {
  text: string
  end: number
  cut: boolean
}

/** The most text held per job (loom's MAX_LOG_CHARS), in characters. */
export const MAX_LOG_CHARS = 524288

/** How often a live job's log is read, in ms. */
export const LOG_POLL_MS = 2000

/**
 * appendLog adds a log page to the log held: a reset page, or no log yet, replaces it; the text is then trimmed to `max`
 * characters at the next line break, and marked cut. `end` is always the page's, loom's byte offset, never a string length.
 */
export function appendLog(held: HeldLog | undefined, page: JobLog, max: number = MAX_LOG_CHARS): HeldLog {
  let next: HeldLog =
    held === undefined || page.reset
      ? { text: page.text, end: page.end, cut: page.cut }
      : { text: held.text + page.text, end: page.end, cut: held.cut }
  if (next.text.length > max) {
    const from = next.text.length - max
    const newline = next.text.indexOf('\n', from)
    next = { ...next, text: next.text.slice(newline >= 0 ? newline + 1 : from), cut: true }
  }
  return next
}

/** logAfter is the `after` of the next read: the held end, undefined (the tail) with no log held. */
export function logAfter(held: HeldLog | undefined): string | undefined {
  return held === undefined ? undefined : String(held.end)
}

/** logStopped says whether a failed read is one that ends the following: loom no longer holds the log, or can't serve logs. */
export function logStopped(error: unknown): boolean {
  const key = getErrorKey(error)
  return key === 'agent_job_log_gone' || key === 'agent_job_log_unavailable'
}

/** logInterval is the query's refetchInterval: every 2 s while the job is live and the log isn't stopped, else off. */
export function logInterval(live: boolean, error: unknown): number | false {
  return live && !logStopped(error) ? LOG_POLL_MS : false
}

/**
 * drainAgain says whether to read once more after a job stopped being live: a read is at most 64 KiB, so while each read
 * moves the end there may be more, and the first that moves nothing is the last.
 */
export function drainAgain(before: HeldLog | undefined, after: HeldLog | undefined): boolean {
  return after !== undefined && (before === undefined || after.end !== before.end)
}

/**
 * shownJob is the job the view shows: the pick while the list holds it, else loom's focus (the lowest running job, 0 for
 * none, absent from an older loom) while listed, else the job shown last while listed, else the first listed, else none.
 */
export function shownJob(jobs: Job[], pick: number | null, focus: number | undefined, last: number | null): number | null {
  const listed = (id: number | null | undefined): id is number => id != null && jobs.some((j) => j.id === id)
  if (listed(pick)) return pick
  if (focus !== undefined && focus > 0 && listed(focus)) return focus
  if (listed(last)) return last
  return jobs.length > 0 ? jobs[0].id : null
}

/** How close to the bottom, in px, a log still follows its new output. */
export const FOLLOW_MARGIN = 40

/** atFollowEdge says whether a scroller is within FOLLOW_MARGIN of its bottom, where new output is followed. */
export function atFollowEdge(scrollTop: number, clientHeight: number, scrollHeight: number): boolean {
  return scrollHeight - scrollTop - clientHeight <= FOLLOW_MARGIN
}

/**
 * agentJobLogQueryKey is the key of one job's held log. It is rooted outside `projects` and outside the session view's
 * key, so the session's polls and the broad invalidations under `projects` never refetch or drop a held log.
 */
export function agentJobLogQueryKey(projectKey: string, itemNumber: number, job: number, namespace?: string): unknown[] {
  return namespacedKey(['agent-job-log', projectKey, itemNumber, job], namespace)
}
