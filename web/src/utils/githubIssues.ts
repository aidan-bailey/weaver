import type { GitHubIssue, IssueFilter, IssueRepo, IssueSummaryRepo, IssueWork } from '@/api/githubIssues'

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
const MAX_ISSUE_NUMBER = 2147483647

/** The values of `work`, in the board's order. */
export const ISSUE_WORK_VALUES: readonly IssueWork[] = ['none', 'todo', 'in_progress', 'done']

const ISSUE_WORK_KEYS: Record<IssueWork, string> = {
  none: 'issues.work.none',
  todo: 'issues.work.todo',
  in_progress: 'issues.work.inProgress',
  done: 'issues.work.done',
}

/** The i18n key of a `work` value. */
export function issueWorkKey(work: IssueWork): string {
  return ISSUE_WORK_KEYS[work]
}

/** The repository's catalog name, or its `full_name` (else the name) when another repository in `repos` has the same name, compared without case. */
export function repoLabel(repo: IssueRepo, repos: IssueRepo[]): string {
  const name = repo.name.toLowerCase()
  const clash = repos.some((r) => r.id !== repo.id && r.name.toLowerCase() === name)
  return clash ? (repo.full_name ?? repo.name) : repo.name
}

/** `weaver#214`, or `acme/weaver#214` when another repository in `repos` has the same name (see `repoLabel`). */
export function issueRef(issue: { repository: IssueRepo; number: number }, repos: IssueRepo[]): string {
  return `${repoLabel(issue.repository, repos)}#${issue.number}`
}

/**
 * The loaded pages' issues, each once, where it first appears. The API pages from the last issue's
 * current update time, so a sync that touches that issue makes the next page repeat ones from the top.
 */
export function uniqueIssues(pages: { data: GitHubIssue[] }[] | undefined): GitHubIssue[] {
  const byId = new Map<string, GitHubIssue>()
  for (const page of pages ?? []) {
    for (const issue of page.data) {
      if (!byId.has(issue.id)) byId.set(issue.id, issue)
    }
  }
  return [...byId.values()]
}

/** `a`, then each repository of `b` whose id is not in the list yet. */
export function mergeIssueRepos(a: IssueRepo[], b: IssueRepo[]): IssueRepo[] {
  const merged = [...a]
  for (const repo of b) {
    if (!merged.some((r) => r.id === repo.id)) merged.push(repo)
  }
  return merged
}

/** A `github_issue_linked` / `github_issue_unlinked` event's issue, labelled `weaver#214` as of the event; null unless the metadata holds a UUID, a name and an issue number. */
export function issueEventRef(
  metadata: Record<string, unknown> | undefined,
): { repositoryId: string; label: string; number: number } | null {
  const { repository_id: repositoryId, repository_name: name, issue_number: number } = metadata ?? {}
  if (typeof repositoryId !== 'string' || !UUID_RE.test(repositoryId)) return null
  if (typeof name !== 'string' || name === '') return null
  if (typeof number !== 'number' || !Number.isInteger(number) || number < 1 || number > MAX_ISSUE_NUMBER) return null
  return { repositoryId, label: `${name}#${number}`, number }
}

/** The query string (`?state=all&label=bug`) the list page left in router state for the back link; `''` unless `state` is `{ issuesSearch }` holding a string that starts with `?` and has no `#`. */
export function issuesBackSearch(state: unknown): string {
  const search = (state as { issuesSearch?: unknown } | null)?.issuesSearch
  return typeof search === 'string' && search.startsWith('?') && !search.includes('#') ? search : ''
}

/** `<projectBase>/issues/<repoId>/<number>`; `projectBase` is the project's path with no trailing slash. */
export function issuePagePath(projectBase: string, repoId: string, number: number): string {
  return `${projectBase}/issues/${repoId}/${number}`
}

/** The route's params as an issue address, or null unless repoId is a UUID and number is 1 to 2147483647 in plain digits. */
export function parseIssueRoute(
  repoId: string | undefined,
  number: string | undefined,
): { repoId: string; number: number } | null {
  if (!repoId || !UUID_RE.test(repoId)) return null
  if (!number || !/^[1-9][0-9]*$/.test(number)) return null
  const n = Number(number)
  if (n > MAX_ISSUE_NUMBER) return null
  return { repoId, number: n }
}

/** Reads state (closed, all), repository (a UUID), label, assignee, q and work; anything else is dropped. */
export function issueFilterFromParams(params: URLSearchParams): IssueFilter {
  const filter: IssueFilter = {}
  const state = params.get('state')
  if (state === 'closed' || state === 'all') filter.state = state
  const repository = params.get('repository')
  if (repository && UUID_RE.test(repository)) filter.repository = repository
  const label = params.get('label')
  if (label) filter.label = label
  const assignee = params.get('assignee')
  if (assignee) filter.assignee = assignee
  const q = params.get('q')?.trim()
  if (q) filter.q = q
  const work = ISSUE_WORK_VALUES.find((w) => w === params.get('work'))
  if (work) filter.work = work
  return filter
}

export type IssuesView = 'list' | 'board'

/** `board` only for `view=board`. */
export function issuesViewFromParams(params: URLSearchParams): IssuesView {
  return params.get('view') === 'board' ? 'board' : 'list'
}

/** The inverse of both readers; omits empty values, `state=open` and the list view. */
export function issueFilterToParams(filter: IssueFilter, view: IssuesView = 'list'): URLSearchParams {
  const params = new URLSearchParams()
  if (view === 'board') params.set('view', view)
  if (filter.state && filter.state !== 'open') params.set('state', filter.state)
  if (filter.repository) params.set('repository', filter.repository)
  if (filter.label) params.set('label', filter.label)
  if (filter.assignee) params.set('assignee', filter.assignee)
  if (filter.q) params.set('q', filter.q)
  if (filter.work) params.set('work', filter.work)
  return params
}

export interface IssueSyncLine {
  /** A repository is pending or syncing. */
  syncing: boolean
  /** A repository has not caught up and its last sync did not fail. */
  firstSync: boolean
  /** The oldest last_synced_at among repositories whose status is not error, or null. */
  lastSyncedAt: string | null
  /** Failing repositories, in order, with the i18n key of the error (`errors.<key>`, or `issues.sync.failed` when the API sent none). */
  errors: { repo: IssueSummaryRepo; key: string }[]
}

export function issueSyncLine(repos: IssueSummaryRepo[]): IssueSyncLine {
  let syncing = false
  let firstSync = false
  let oldest: string | null = null
  const errors: IssueSyncLine['errors'] = []
  for (const repo of repos) {
    const { status, error, caught_up, last_synced_at } = repo.sync
    if (status === 'pending' || status === 'syncing') syncing = true
    if (status === 'error') {
      errors.push({ repo, key: error ? `errors.${error}` : 'issues.sync.failed' })
      continue
    }
    if (!caught_up) firstSync = true
    if (last_synced_at && (oldest === null || Date.parse(last_synced_at) < Date.parse(oldest))) oldest = last_synced_at
  }
  return { syncing, firstSync, lastSyncedAt: oldest, errors }
}

/** How often to refetch the summary: 5000 while syncing, 15000 during a first sync, else 60000; always 60000 when `syncEnabled` is false, since nothing will change fast. */
export function issueSummaryPollMs(repos: IssueSummaryRepo[], syncEnabled = true): number {
  if (!syncEnabled) return 60000
  const line = issueSyncLine(repos)
  if (line.syncing) return 5000
  if (line.firstSync) return 15000
  return 60000
}

/** The newest last_synced_at, or '' when there is none; a change means a sync finished. */
export function latestIssueSync(repos: IssueSummaryRepo[]): string {
  let newest = ''
  for (const repo of repos) {
    const at = repo.sync.last_synced_at
    if (at && (newest === '' || Date.parse(at) > Date.parse(newest))) newest = at
  }
  return newest
}

/** Colours for a label chip, or null unless `color` is exactly six hex digits. Text is #000000 on a light background (luminance 0.6 or more by 0.299r + 0.587g + 0.114b over 255), else #ffffff. */
export function labelChipStyle(color: string): { backgroundColor: string; color: string } | null {
  if (!/^[0-9a-fA-F]{6}$/.test(color)) return null
  const r = parseInt(color.slice(0, 2), 16)
  const g = parseInt(color.slice(2, 4), 16)
  const b = parseInt(color.slice(4, 6), 16)
  const luminance = (0.299 * r + 0.587 * g + 0.114 * b) / 255
  return { backgroundColor: `#${color}`, color: luminance >= 0.6 ? '#000000' : '#ffffff' }
}

/** `href` if it is an absolute http or https URL, else null. */
export function safeLinkHref(href: string | undefined): string | null {
  return href && /^https?:\/\/[^\s]/i.test(href) ? href : null
}

/** `src` if it is an absolute https URL, else null. */
export function safeImageSrc(src: string | undefined): string | null {
  return src && /^https:\/\/[^\s]/i.test(src) ? src : null
}

/** The i18n key of an issue's state: issues.state.open, issues.state.notPlanned (closed, state_reason not_planned) or issues.state.closed. */
export function issueStateKey(issue: Pick<GitHubIssue, 'state' | 'state_reason'>): string {
  if (issue.state === 'open') return 'issues.state.open'
  return issue.state_reason === 'not_planned' ? 'issues.state.notPlanned' : 'issues.state.closed'
}
