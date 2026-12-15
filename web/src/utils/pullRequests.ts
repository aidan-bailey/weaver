import type {
  OpenableSession,
  PullRequestComment,
  PullRequestDetail,
  PullRequestEvent,
  PullRequestFilter,
  PullRequestState,
} from '@/api/pullRequests'

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
const MAX_PULL_NUMBER = 2147483647

/** `weaver!12`: the repository's catalog name and the pull request's number. */
export function pullRef(pr: { repository: { name: string }; number: number }): string {
  return `${pr.repository.name}!${pr.number}`
}

/** `<projectBase>/pull-requests/<repoId>/<number>`; `projectBase` is the project's path with no trailing slash. */
export function pullRequestPath(projectBase: string, repoId: string, number: number): string {
  return `${projectBase}/pull-requests/${repoId}/${number}`
}

/** The sessions newest first by `created_at`, ties by ID descending (the newer session has the larger ID). */
export function sessionsNewestFirst(sessions: OpenableSession[]): OpenableSession[] {
  return [...sessions].sort((a, b) => {
    const dt = Date.parse(b.created_at) - Date.parse(a.created_at)
    if (dt !== 0) return dt
    return a.id < b.id ? 1 : a.id > b.id ? -1 : 0
  })
}

/** The newest session that has no open pull request, or null when every session has one. */
export function newestFreeSession(sessions: OpenableSession[]): OpenableSession | null {
  return sessionsNewestFirst(sessions).find((s) => s.open_pull_request === null) ?? null
}

/** The route's params as a pull request address, or null unless repoId is a UUID and number is 1 to 2147483647 in plain digits. */
export function parsePullRoute(
  repoId: string | undefined,
  number: string | undefined,
): { repoId: string; number: number } | null {
  if (!repoId || !UUID_RE.test(repoId)) return null
  if (!number || !/^[1-9][0-9]*$/.test(number)) return null
  const n = Number(number)
  if (n > MAX_PULL_NUMBER) return null
  return { repoId, number: n }
}

/** The i18n key of a pull request's state: pullRequests.state.open, .closed or .merged. */
export function pullStateKey(state: PullRequestState): string {
  return `pullRequests.state.${state}`
}

export type TimelineEntry =
  | { kind: 'event'; at: string; event: PullRequestEvent }
  | { kind: 'comment'; at: string; comment: PullRequestComment }

function entryId(e: TimelineEntry): string {
  return e.kind === 'event' ? e.event.id : e.comment.id
}

/** Events and comments in one list, oldest first by `created_at`; at one instant an event comes before a comment, and entries of one kind go by ID. */
export function buildTimeline(events: PullRequestEvent[], comments: PullRequestComment[]): TimelineEntry[] {
  const entries: TimelineEntry[] = [
    ...events.map((event): TimelineEntry => ({ kind: 'event', at: event.created_at, event })),
    ...comments.map((comment): TimelineEntry => ({ kind: 'comment', at: comment.created_at, comment })),
  ]
  return entries.sort((a, b) => {
    const dt = Date.parse(a.at) - Date.parse(b.at)
    if (dt !== 0) return dt
    if (a.kind !== b.kind) return a.kind === 'event' ? -1 : 1
    const ia = entryId(a)
    const ib = entryId(b)
    return ia < ib ? -1 : ia > ib ? 1 : 0
  })
}

/** What the page tells the reader about the mirror, in this order. */
export type PullRequestNotice =
  | 'not_in_mirror'
  | 'mirror_behind'
  | 'base_missing'
  | 'commits_gone'
  | 'branch_deleted'
  | 'already_in_base'

/**
 * The notices that apply, in the union's order. `errorKey` is the compare's error key and `alreadyInBase` its flag.
 * `mirror_behind` needs a stored head: with none, `not_in_mirror` already says the branch has not reached the mirror.
 */
export function pullRequestNotices(
  pr: PullRequestDetail,
  compare: { errorKey?: string; alreadyInBase?: boolean },
): PullRequestNotice[] {
  const notices: PullRequestNotice[] = []
  if (pr.head_commit === null) notices.push('not_in_mirror')
  const s = pr.session
  if (pr.head_commit !== null && s && s.ended_at === null && s.head !== null && s.head !== pr.head_commit) {
    notices.push('mirror_behind')
  }
  if (compare.errorKey === 'pull_request_base_missing') notices.push('base_missing')
  if (compare.errorKey === 'pull_request_commits_gone') notices.push('commits_gone')
  if (pr.branch_deleted_at !== null) notices.push('branch_deleted')
  if (compare.alreadyInBase) notices.push('already_in_base')
  return notices
}

/** The first seven characters of a commit hash, or '' for none. */
export function shortHash(hash: string | null): string {
  return hash ? hash.slice(0, 7) : ''
}

/** Reads state (closed, merged, all; anything else is open) and repository (a UUID). */
export function pullFilterFromParams(params: URLSearchParams): PullRequestFilter {
  const s = params.get('state')
  const state = s === 'closed' || s === 'merged' || s === 'all' ? s : 'open'
  const repository = params.get('repository')
  return repository && UUID_RE.test(repository) ? { state, repository } : { state }
}

/** The inverse; omits `state=open` and an empty repository, so the default list has a clean URL. */
export function pullFilterToParams(f: PullRequestFilter): URLSearchParams {
  const params = new URLSearchParams()
  if (f.state !== 'open') params.set('state', f.state)
  if (f.repository) params.set('repository', f.repository)
  return params
}
