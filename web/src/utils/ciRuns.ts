import type { CIFilter } from '@/api/ciRuns'
import type { CISyncSettings } from '@/api/systemSettings'
import { isForbidden, isNotFound } from '@/utils/apiError'
import { formatSyncMinutes, SYNC_MINUTES_RANGE, syncMinutesToSeconds } from '@/utils/syncMinutes'

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
const FILTER_STATES: readonly string[] = ['running', 'failed', 'succeeded', 'cancelled']

/** The part of a repository's CI sync the helpers read; `CISync` satisfies it. */
export type CISyncLike = {
  status: string
  error: string | null
  caught_up: boolean
  /** The last sync had no credential: the next is an anonymous interval away. */
  anonymous: boolean
  active: boolean
  last_synced_at: string | null
  changed_at: string | null
}

/** Reads state (running, failed, succeeded, cancelled), repository (a UUID) and branch (trimmed); anything else is dropped. */
export function ciFilterFromParams(params: URLSearchParams): CIFilter {
  const filter: CIFilter = {}
  const repository = params.get('repository')
  if (repository && UUID_RE.test(repository)) filter.repository = repository
  const branch = params.get('branch')?.trim()
  if (branch) filter.branch = branch
  const state = params.get('state')
  if (state && FILTER_STATES.includes(state)) filter.state = state as CIFilter['state']
  return filter
}

/** The inverse; omits empty values. */
export function ciFilterToParams(filter: CIFilter): URLSearchParams {
  const params = new URLSearchParams()
  if (filter.repository) params.set('repository', filter.repository)
  if (filter.branch) params.set('branch', filter.branch)
  if (filter.state) params.set('state', filter.state)
  return params
}

/** `<base>/<repoId>/<runId>`; `base` is the CI page's path with no trailing slash. */
export function ciRunPath(base: string, repoId: string, runId: number): string {
  return `${base}/${repoId}/${runId}`
}

/** The route's params as a run address, or null unless repoId is a UUID and runId is 1 to 2^53-1 in plain digits (the API's own range). */
export function parseCIRunRoute(
  repoId: string | undefined,
  runId: string | undefined,
): { repoId: string; runId: number } | null {
  if (!repoId || !UUID_RE.test(repoId)) return null
  if (!runId || !/^[1-9][0-9]*$/.test(runId)) return null
  const n = Number(runId)
  if (!Number.isSafeInteger(n)) return null
  return { repoId, runId: n }
}

/** The query string (`?state=failed`) the list page left in router state for the back link; `''` unless `search` is a string that starts with `?` and has no `#`. */
export function ciBackSearch(search: unknown): string {
  return typeof search === 'string' && search.startsWith('?') && !search.includes('#') ? search : ''
}

/**
 * How often to refetch the summary: 5000 while a repository is active, pending, syncing or, read with a credential,
 * not caught up without an error (its next sync comes at once), else 30000; always 60000 when `syncEnabled` is false.
 * A repository read without a credential that is not caught up waits an anonymous interval for its next sync, so it
 * is no reason to poll every 5 s.
 */
export function ciSummaryPollMs(repos: { sync: CISyncLike }[], syncEnabled: boolean): number {
  if (!syncEnabled) return 60000
  const busy = repos.some(({ sync }) => {
    if (sync.active || sync.status === 'pending' || sync.status === 'syncing') return true
    return !sync.anonymous && !sync.caught_up && sync.status !== 'error' && !sync.error
  })
  return busy ? 5000 : 30000
}

function newest(values: (string | null)[]): string | null {
  let best: string | null = null
  for (const v of values) {
    if (v && (best === null || Date.parse(v) > Date.parse(best))) best = v
  }
  return best
}

/** The newest last_synced_at, or null when there is none. */
export function latestCISync(repos: { sync: CISyncLike }[]): string | null {
  return newest(repos.map((r) => r.sync.last_synced_at))
}

/** The newest changed_at, or null when there is none; a move means a run or job changed, so the lists are stale. */
export function latestCIChange(repos: { sync: CISyncLike }[]): string | null {
  return newest(repos.map((r) => r.sync.changed_at))
}

/** How far a gate row's own sync may trail the newest before the row shows it. */
const GATE_ROW_SYNC_LAG_MS = 60000

/**
 * What a gate row says of its own repository's sync, given `newest` (latestCISync of the summary): its
 * `last_synced_at` when that is more than a minute behind the newest, `{ syncedAt: null }` when it was never synced
 * while another was, else null (the sync line's time holds for it). So an old gate never reads as fresh.
 */
export function ciGateRowSync(sync: CISyncLike, newest: string | null): { syncedAt: string | null } | null {
  if (newest === null) return null
  if (sync.last_synced_at === null) return { syncedAt: null }
  const own = Date.parse(sync.last_synced_at)
  const best = Date.parse(newest)
  if (Number.isNaN(own) || Number.isNaN(best)) return null
  return best - own > GATE_ROW_SYNC_LAG_MS ? { syncedAt: sync.last_synced_at } : null
}

/**
 * Whole seconds a run took: start to `updated_at` when it is finished, start to `now` (epoch ms) while it runs.
 * Null without a start or with an unparseable date; never negative.
 */
export function ciDurationSeconds(
  run: { started_at: string | null; updated_at: string; state: string },
  now: number,
): number | null {
  if (!run.started_at) return null
  const start = Date.parse(run.started_at)
  const end = run.state === 'running' ? now : Date.parse(run.updated_at)
  if (Number.isNaN(start) || Number.isNaN(end)) return null
  return Math.max(0, Math.floor((end - start) / 1000))
}

/** `''` for null, else `41s`, `6m 02s` or `1h 04m`. */
export function formatCIDuration(seconds: number | null): string {
  if (seconds === null || !Number.isFinite(seconds)) return ''
  const s = Math.max(0, Math.floor(seconds))
  const pad = (n: number) => String(n).padStart(2, '0')
  if (s < 60) return `${s}s`
  if (s < 3600) return `${Math.floor(s / 60)}m ${pad(s % 60)}s`
  return `${Math.floor(s / 3600)}h ${pad(Math.floor((s % 3600) / 60))}m`
}

/** `CI #812`, or `#812` when the workflow has no name. */
export function ciRunLabel(run: { name: string; run_number: number }): string {
  const name = run.name.trim()
  return name ? `${name} #${run.run_number}` : `#${run.run_number}`
}

/** The first seven characters of a commit SHA. */
export function shortSha(sha: string): string {
  return sha.slice(0, 7)
}

const FAILED_KEYS = new Map([
  ['timed_out', 'ci.state.timedOut'],
  ['startup_failure', 'ci.state.startupFailure'],
])
const OTHER_KEYS = new Map([
  ['skipped', 'ci.state.skipped'],
  ['neutral', 'ci.state.neutral'],
  ['action_required', 'ci.state.actionRequired'],
  ['stale', 'ci.state.stale'],
])

/** The i18n key naming a run's, job's or step's state; a failed or other state names its conclusion when it is one Weaver knows. */
export function ciStateLabelKey(state: string, conclusion: string | null): string {
  switch (state) {
    case 'running':
    case 'succeeded':
    case 'cancelled':
      return `ci.state.${state}`
    case 'failed':
      return (conclusion && FAILED_KEYS.get(conclusion)) || 'ci.state.failed'
    case 'other':
      return (conclusion && OTHER_KEYS.get(conclusion)) || 'ci.state.other'
    default:
      return 'ci.state.other'
  }
}

/** What the sync line shows: the newest sync, whether any repository is pending or syncing, and each failed one with `errors.<key>` (null: no key, show the fallback). */
export function ciSyncLine<R extends { repository: unknown; sync: CISyncLike }>(
  repos: R[],
): { lastSyncedAt: string | null; syncing: boolean; errors: { repository: R['repository']; key: string | null }[] } {
  const errors: { repository: R['repository']; key: string | null }[] = []
  let syncing = false
  for (const { repository, sync } of repos) {
    if (sync.status === 'pending' || sync.status === 'syncing') syncing = true
    if (sync.status === 'error') errors.push({ repository, key: sync.error ? `errors.${sync.error}` : null })
  }
  return { lastSyncedAt: latestCISync(repos), syncing, errors }
}

const LOG_NOTE_KEYS: Record<string, string> = {
  pending: 'ci.log.pending',
  gone: 'ci.log.gone',
  too_large: 'ci.log.tooLarge',
  needs_credential: 'ci.log.needsCredential',
}

/** The notes to show beside a job's log excerpt: one for each log state but `stored` and `none`, and one when lines were dropped. */
export function ciLogNoteKeys(log: { state: string; truncated: boolean }): string[] {
  const keys: string[] = []
  const stateKey = LOG_NOTE_KEYS[log.state]
  if (stateKey) keys.push(stateKey)
  if (log.truncated) keys.push('ci.log.truncated')
  return keys
}

/**
 * Whole seconds a job or step took: start to `completed_at` when finished, start to `now` (epoch ms) while it runs.
 * Null without a start, finished without a completion, or with an unparseable date; never negative.
 */
export function ciJobDurationSeconds(
  job: { started_at: string | null; completed_at: string | null; state: string },
  now: number,
): number | null {
  if (!job.started_at) return null
  const start = Date.parse(job.started_at)
  const end = job.state === 'running' ? now : job.completed_at ? Date.parse(job.completed_at) : NaN
  if (Number.isNaN(start) || Number.isNaN(end)) return null
  return Math.max(0, Math.floor((end - start) / 1000))
}

/**
 * The note for a run whose jobs are not in the copy, or null once they are. A running or failed run's jobs are
 * still to be copied by a later sync; any other run's are never copied (Weaver copies jobs only for runs it saw
 * unfinished or failed).
 */
export function ciJobsNoteKey(run: { jobs_read: boolean; state: string }): string | null {
  if (run.jobs_read) return null
  return run.state === 'running' || run.state === 'failed' ? 'ci.run.jobsPending' : 'ci.run.jobsNotCopied'
}

/**
 * How often to refetch a run's page: every 5 s while the run is running; after it failed, until its jobs are copied;
 * and while a job is still shown running or a log is pending, whatever the run's state. Else false (no polling).
 * A sync writes the run, then its jobs, then the logs, up to a minute apart, so a page that stopped at the first
 * would keep "still being fetched" until a reload.
 */
export function ciRunPollMs(run: {
  state: string
  jobs_read: boolean
  jobs: { state: string; log: { state: string } }[]
}): number | false {
  if (run.state === 'running') return 5000
  if (run.state === 'failed' && !run.jobs_read) return 5000
  if (run.jobs.some((job) => job.state === 'running' || job.log.state === 'pending')) return 5000
  return false
}

/** Whether a CI query's polling stops on this error: only a 403 or a 404, which a retry will not change. */
export function ciPollStops(err: unknown): boolean {
  return isForbidden(err) || isNotFound(err)
}

/** What the run lists' refresh last saw: the summary's key and its newest `changed_at`. */
export type CIChangeSeen = { key: string; value: string | null } | null

/**
 * One step of the run lists' refresh: the first value under a key (the first summary of a scope or repository) is
 * only remembered, and a later value under the same key that differs asks for a refresh.
 */
export function ciChangeStep(seen: CIChangeSeen, key: string, latest: string | null): { seen: CIChangeSeen; refresh: boolean } {
  if (seen === null || seen.key !== key) return { seen: { key, value: latest }, refresh: false }
  if (seen.value === latest) return { seen, refresh: false }
  return { seen: { key, value: latest }, refresh: true }
}

/** The branch a run is shown under, or null when it has none (a run GitHub reports without a head branch): the page leaves the row out. */
export function ciRunBranch(run: { head_branch: string | null }): string | null {
  return run.head_branch !== null && run.head_branch.trim() !== '' ? run.head_branch : null
}

/** The CI sync settings as the card's fields hold them: text for the numbers, the anonymous interval in minutes. */
export interface CISyncForm {
  enabled: boolean
  /** Seconds. */
  interval: string
  /** Seconds. */
  activeInterval: string
  /** Minutes. */
  anonMinutes: string
}

/** What is wrong with a form: the field out of range or not a number of the kind it takes, or the order of the two intervals. */
export type CISettingsError = 'interval' | 'activeInterval' | 'anonInterval' | 'activeAboveInterval'

// The ranges the API accepts (api/internal/model/ci_sync_settings.go).
const CI_INTERVAL_RANGE = [15, 86400] as const
const CI_ACTIVE_INTERVAL_RANGE = [5, 3600] as const

/** The number in `text` (surrounding spaces ignored) when it is ASCII digits only and within the range, else null. */
function parseInRange(text: string, [min, max]: readonly [number, number]): number | null {
  const trimmed = text.trim()
  if (!/^[0-9]+$/.test(trimmed)) return null
  const n = Number(trimmed)
  return n >= min && n <= max ? n : null
}

/** The form for the server's settings; an anonymous interval that is not whole minutes shows as decimal minutes. */
export function ciSettingsToForm(settings: CISyncSettings): CISyncForm {
  return {
    enabled: settings.enabled,
    interval: String(settings.interval_seconds),
    activeInterval: String(settings.active_interval_seconds),
    anonMinutes: formatSyncMinutes(settings.anon_interval_seconds),
  }
}

/** Whether the draft holds a value that differs from the server's: the edits that "Use the defaults" would discard. */
export function ciDraftChanged(draft: Partial<CISyncForm>, server: CISyncForm): boolean {
  return (Object.keys(draft) as (keyof CISyncForm)[]).some((key) => draft[key] !== undefined && draft[key] !== server[key])
}

/** The first thing wrong with the form, or null when the API will take it. A range error comes before the order. */
export function ciSettingsError(form: CISyncForm): CISettingsError | null {
  const interval = parseInRange(form.interval, CI_INTERVAL_RANGE)
  if (interval === null) return 'interval'
  const active = parseInRange(form.activeInterval, CI_ACTIVE_INTERVAL_RANGE)
  if (active === null) return 'activeInterval'
  if (syncMinutesToSeconds(form.anonMinutes, SYNC_MINUTES_RANGE) === null) return 'anonInterval'
  return active > interval ? 'activeAboveInterval' : null
}

/**
 * The settings to send for the form, or null while it has an error. The anonymous interval is minutes × 60, except
 * while the minutes still show what `base` (the server's settings) produced: then the server's own seconds are kept,
 * so an edit elsewhere never turns a stored 90 s into 120 s.
 */
export function ciFormToSettings(form: CISyncForm, base?: CISyncSettings): CISyncSettings | null {
  if (ciSettingsError(form) !== null) return null
  const anon = syncMinutesToSeconds(form.anonMinutes, SYNC_MINUTES_RANGE, base?.anon_interval_seconds)
  if (anon === null) return null
  return {
    enabled: form.enabled,
    interval_seconds: Number(form.interval.trim()),
    active_interval_seconds: Number(form.activeInterval.trim()),
    anon_interval_seconds: anon,
  }
}
