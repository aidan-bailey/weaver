import type {
  OpenableSession,
  PullRequestCompare,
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
  | 'landed_on_base'
  | 'not_pushed'

/**
 * The notices that apply, in the union's order. `errorKey` is the compare's error key, `alreadyInBase` its flag and
 * `landedInBase` its answer on whether a merged pull request's commit is on the mirror's base (null: it could not check).
 * `mirror_behind` needs a stored head: with none, `not_in_mirror` already says the branch has not reached the mirror.
 */
export function pullRequestNotices(
  pr: PullRequestDetail,
  compare: { errorKey?: string; alreadyInBase?: boolean; landedInBase?: boolean | null },
): PullRequestNotice[] {
  const notices: PullRequestNotice[] = []
  if (pr.head_commit === null) notices.push('not_in_mirror')
  const s = pr.session
  // The heads worker follows open pull requests only, so a session that keeps committing is not "behind" a closed or merged one.
  if (pr.state === 'open' && pr.head_commit !== null && s && s.ended_at === null && s.head !== null && s.head !== pr.head_commit) {
    notices.push('mirror_behind')
  }
  if (compare.errorKey === 'pull_request_base_missing') notices.push('base_missing')
  if (compare.errorKey === 'pull_request_commits_gone') notices.push('commits_gone')
  if (pr.branch_deleted_at !== null) notices.push('branch_deleted')
  // On an open pull request the compare flags commits on the base. With no merge base stored they were there when the
  // mirror first showed the branch, so the diff is empty; with one, they reached the base later (a Land) and the
  // compare shows the changes against that stored merge base.
  // Both are about an open pull request; once merged, the merge itself says the commits are on the base.
  if (compare.alreadyInBase && pr.state !== 'merged') notices.push(pr.merge_base === null ? 'already_in_base' : 'landed_on_base')
  if (pr.state === 'merged' && compare.landedInBase === false) notices.push('not_pushed')
  return notices
}

/** Why Merge is off: the mirror has no head, the repository is not a GitHub one, or the pull request is not (yet) on GitHub at the stored head. */
export type MergeBlock = 'not_in_mirror' | 'unsupported' | 'not_on_github' | 'sending'

/**
 * What stops a merge, or null. The head is checked first: with none stored there is nothing to merge. A conflict or a
 * missing review is no block: the copy may be stale, and GitHub's answer to the press is the truth. A session plays no
 * part: GitHub merges the stored head, whoever opened the pull request and whether or not its session lives.
 */
export function mergeBlock(pr: PullRequestDetail): MergeBlock | null {
  if (pr.head_commit === null) return 'not_in_mirror'
  if (pr.github === null) return 'unsupported'
  if (pr.github.number === null) return 'not_on_github'
  if (pr.github.head !== pr.head_commit) return 'sending'
  return null
}

/** The one line the page says about the pull request's GitHub side. */
export type GitHubNotice = 'failed' | 'sending' | 'head_pending' | 'conflicts' | 'blocked'

/**
 * The notice for an open pull request, or null: a stored error first, then the branch on its way (no GitHub number
 * while the mirror holds a head; GitHub at another head), then what GitHub says of a merge. A closed or merged pull
 * request needs none.
 */
export function githubNotice(pr: PullRequestDetail): GitHubNotice | null {
  const gh = pr.github
  if (!gh || pr.state !== 'open') return null
  if (gh.error) return 'failed'
  if (gh.number === null) return pr.head_commit === null ? null : 'sending'
  if (gh.head !== pr.head_commit) return 'head_pending'
  if (gh.mergeable_state === 'dirty') return 'conflicts'
  if (gh.mergeable_state === 'blocked') return 'blocked'
  return null
}

const PULL_POLL_MS = 5000

/**
 * How often the page's pull request refetches: while an open pull request waits for the worker (its branch is being
 * sent, GitHub has not the latest commit, or GitHub has not yet said whether it can be merged), else never. A stored
 * GitHub error waits for a person, so it stops the poll; Try again refetches.
 */
export function pullRequestPollMs(pr: PullRequestDetail | undefined): number | false {
  if (!pr || pr.state !== 'open') return false
  if (pr.github?.error) return false
  const notice = githubNotice(pr)
  if (notice === 'sending' || notice === 'head_pending') return PULL_POLL_MS
  if (pr.github && pr.github.number !== null && pr.github.mergeable === null) return PULL_POLL_MS
  return false
}

/** A translate function, as the part of i18next's `t` that `githubFailureText` uses. */
type Translate = (key: string, options?: Record<string, unknown>) => string

/** A value no text holds: `githubFailureText` fills `{{detail}}` with it to find out whether a text has the placeholder. */
const DETAIL_PROBE = '\u0001detail\u0001'

/**
 * The text of a stored GitHub error: `text` is `errors.<key>`, and `detail` (GitHub's own words, null for a viewer
 * or when there are none) is either already inside `text`, for a text with a `{{detail}}` placeholder, or left in
 * `detail` for the caller to draw after it as a separate plain-text child. The detail shows exactly once; with none,
 * the placeholder and the colon before it are dropped, whichever colon the language uses.
 */
export function githubFailureText(t: Translate, key: string, detail: string | null): { text: string; detail: string | null } {
  const path = `errors.${key}`
  const words = detail?.trim() ? detail : null
  const hasPlaceholder = t(path, { detail: DETAIL_PROBE }).includes(DETAIL_PROBE)
  if (!hasPlaceholder) return { text: t(path), detail: words }
  if (words === null) return { text: t(path, { detail: '' }).replace(/[\s:\uFF1A]+$/, ''), detail: null }
  return { text: t(path, { detail: words }), detail: null }
}

/**
 * Which `pull_request_already_open` conflict an open request met: `session` (the session's own pull request, opened
 * meanwhile) or `branch` (an open pull request already on the branch, its `number` and `branch` in the params);
 * null for any other error.
 */
export function openConflictKind(errorKey: string | undefined, params: Record<string, string> | undefined): 'session' | 'branch' | null {
  if (errorKey !== 'pull_request_already_open') return null
  return params?.number ? 'branch' : 'session'
}

/** A group of a project's pull request queries: the one pull request's detail, events or compare, the lists, the items' tabs, the Open dialog's sessions. */
export type PullRequestScope = 'detail' | 'events' | 'compare' | 'lists' | 'item' | 'sessions'

/**
 * The queries a change to one pull request refreshes. An edit changes the title and description, which the compare
 * (it re-runs git on the mirror) does not read; a close or reopen changes what the compare reports, and whether a
 * session still has an open pull request for the Open dialog.
 */
export function pullRequestRefreshScopes(change: 'edit' | 'close' | 'reopen'): PullRequestScope[] {
  const scopes: PullRequestScope[] = ['detail', 'events', 'lists', 'item']
  return change === 'edit' ? scopes : [...scopes, 'compare', 'sessions']
}

export type MergeCloseChoice = { offered: boolean; byDefault: boolean; ahead: boolean }

/**
 * The merge dialog's tick for closing the session: `offered` while the session is live and the page can close it
 * (`canClose`: the page has the session's item); `ahead` when loom reports a head for it that is not the commit the
 * merge lands (closing then deletes commits the merge does not carry unless they are pushed); `byDefault` (the tick
 * starts on) when offered and not ahead. An unreported head is no difference.
 */
export function mergeCloseChoice(
  pr: Pick<PullRequestDetail, 'session'>,
  head: string,
  canClose: boolean,
): MergeCloseChoice {
  const s = pr.session
  const offered = canClose && !!s && s.ended_at === null
  const ahead = offered && s.head !== null && s.head !== head
  return { offered, byDefault: offered && !ahead, ahead }
}

/**
 * Whether the merge dialog's tick is on: the user's pick (`picked`) once they touched it, else the default as it
 * stands now, which a refetch can turn off when the session turns out to be ahead. Never on when nothing is offered.
 */
export function mergeCloseTicked(choice: MergeCloseChoice, touched: boolean, picked: boolean): boolean {
  return choice.offered && (touched ? picked : choice.byDefault)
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

/**
 * Whether the list shows its repository filter, and whether the repository the address names needs an option of its
 * own. The filter shows for a project with several repositories, and whenever the address names one, so a stale
 * `?repository=` (the list answers it with an empty page, not an error) can always be cleared. `unknown`: the loaded
 * repositories don't hold the named one. `pending`: the repositories are not known (loading, or their query failed),
 * so the named one gets a neutral option rather than "All repositories" or a claim that it is not the project's.
 */
export function repositoryFilterView(repos: { id: string }[] | undefined, selected?: string): { shown: boolean; unknown: boolean; pending: boolean } {
  return {
    shown: (repos?.length ?? 0) > 1 || !!selected,
    unknown: !!selected && repos !== undefined && !repos.some((repo) => repo.id === selected),
    pending: !!selected && repos === undefined,
  }
}

/**
 * Whether the open comment edit holds text that differs from the comment's saved body. An edit of a comment no longer
 * listed (deleted elsewhere), or before the comments load, has nothing to lose.
 */
export function commentEditUnsaved(editing: { id: string; body: string } | null, comments: { id: string; body: string }[] | undefined): boolean {
  if (!editing) return false
  const saved = comments?.find((c) => c.id === editing.id)
  return saved !== undefined && editing.body !== saved.body
}

export type PullTab = 'conversation' | 'commits' | 'files'

/** The page's tab from `?tab=`; a missing or unknown value reads as conversation. */
export function pullTabFromParam(value: string | null): PullTab {
  return value === 'commits' || value === 'files' ? value : 'conversation'
}

/** A tab's count: the number, with `+` after it when the list was cut short. */
export function countLabel(count: number, truncated: boolean): string {
  return truncated ? `${count}+` : String(count)
}

/** A hash in an event's metadata, shortened; '' when the field is missing or not a string. */
function metaHash(value: unknown): string {
  return typeof value === 'string' ? shortHash(value) : ''
}

/** A timeline event's line: its i18n key and params, and `sentence` when it is a whole sentence drawn without the actor. */
export type EventLine = { key: string; params: Record<string, string>; sentence?: true }

/**
 * The i18n key and params of a timeline event's line, after the actor's name. Hashes are shortened. A merged event's
 * `base` is the branch loom merged into; an event that has none (or an empty one) reads `baseBranch`, the pull request's.
 * A close or reopen made on GitHub has no actor, so its line is a sentence of its own.
 */
export function eventLine(event: PullRequestEvent, projectKey: string, baseBranch: string): EventLine {
  const meta = event.metadata ?? {}
  switch (event.event_type) {
    case 'pushed': {
      const from = metaHash(meta.from)
      const to = metaHash(meta.to)
      return from === ''
        ? { key: 'pullRequests.event.pushedFirst', params: { to } }
        : { key: 'pullRequests.event.pushed', params: { from, to } }
    }
    case 'item_linked':
    case 'item_unlinked': {
      const n = meta.item_number
      return { key: `pullRequests.event.${event.event_type}`, params: { item: typeof n === 'number' ? `${projectKey}-${n}` : '' } }
    }
    case 'github_opened': {
      const n = meta.number
      return { key: 'pullRequests.event.github_opened', params: { number: typeof n === 'number' ? String(n) : '' } }
    }
    case 'merged': {
      // A merge GitHub made: the base is GitHub's and the commit is its merge commit.
      if (meta.via === 'github') return { key: 'pullRequests.event.mergedOnGitHub', params: { commit: metaHash(meta.commit) } }
      const base = typeof meta.base === 'string' && meta.base !== '' ? meta.base : baseBranch
      return { key: 'pullRequests.event.merged', params: { commit: metaHash(meta.commit), base } }
    }
    case 'closed':
    case 'reopened':
      if (meta.via === 'github') return { key: `pullRequests.event.${event.event_type}OnGitHub`, params: {}, sentence: true }
      return { key: `pullRequests.event.${event.event_type}`, params: {} }
    case 'opened':
    case 'edited':
    case 'branch_deleted':
      return { key: `pullRequests.event.${event.event_type}`, params: {} }
    default:
      return { key: 'pullRequests.event.unknown', params: {} }
  }
}

/** The compare answers that are notices, not errors: the mirror lacks the branch, the base branch, or a stored commit. */
const NOTICE_COMPARE_KEYS = new Set(['pull_request_not_in_mirror', 'pull_request_base_missing', 'pull_request_commits_gone'])

/** What the Commits and Files tabs show for the compare query. */
export type CompareView =
  | { kind: 'loading' }
  /** No compare to show; a notice above the tabs says why. */
  | { kind: 'unavailable' }
  /** Any other error, which the tabs show inline. */
  | { kind: 'failed'; error: unknown }
  | { kind: 'ready'; compare: PullRequestCompare }

/**
 * The compare query as a tab view. `enabled` is whether the page asked for it at all (a pull request with no stored
 * head has nothing to compare); an answer wins over a later error, since the query keeps its data.
 */
export function compareView(q: { data?: PullRequestCompare; error: unknown; errorKey?: string; enabled: boolean }): CompareView {
  if (q.data) return { kind: 'ready', compare: q.data }
  if (!q.enabled) return { kind: 'unavailable' }
  if (q.error) return q.errorKey && NOTICE_COMPARE_KEYS.has(q.errorKey) ? { kind: 'unavailable' } : { kind: 'failed', error: q.error }
  return { kind: 'loading' }
}
