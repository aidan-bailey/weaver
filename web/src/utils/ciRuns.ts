import type { CIFilter } from '@/api/ciRuns'

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
const FILTER_STATES: readonly string[] = ['running', 'failed', 'succeeded', 'cancelled']

/** The part of a repository's CI sync the helpers read; `CISync` satisfies it. */
export type CISyncLike = {
  status: string
  error: string | null
  caught_up: boolean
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

/** How often to refetch the summary: 5000 while a repository is active, pending, syncing or on its first read (not caught up, no error), else 30000; always 60000 when `syncEnabled` is false. */
export function ciSummaryPollMs(repos: { sync: CISyncLike }[], syncEnabled: boolean): number {
  if (!syncEnabled) return 60000
  const busy = repos.some(({ sync }) => {
    if (sync.active || sync.status === 'pending' || sync.status === 'syncing') return true
    return !sync.caught_up && sync.status !== 'error' && !sync.error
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
