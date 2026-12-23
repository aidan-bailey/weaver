import { api, nsPrefix } from './client'
import type { PatchFile } from './loomTypes'
import type { WorkItemWarning } from '@/utils/dependencies'
import type { MarkedUser } from '@/utils/userKind'

interface DataResponse<T> {
  data: T
}

export type PullRequestState = 'open' | 'closed' | 'merged'

/** The account behind a pull request, comment or event. Where a field is typed `PullRequestAuthor | null`, null means the account is gone or the worker wrote it. */
export interface PullRequestAuthor extends MarkedUser {
  id: string
  display_name: string
  avatar_url: string | null
}

export interface PullRequestRepo {
  id: string
  name: string
  full_name: string | null
}

/**
 * The pull request's counterpart on GitHub, or null (on `PullRequestBase.github`) when the repository is not a GitHub
 * one or the mirror is off. Every field is null until it is known. `error` is a stored error key (an `errors.<key>`
 * text) and `detail` GitHub's own words about it, sent only to callers who may write the pull request and never on a
 * list row; both are text from GitHub, so draw them as plain text.
 */
export interface PullRequestGitHub {
  number: number | null
  url: string | null
  /** The commit GitHub's pull request holds. */
  head: string | null
  mergeable: boolean | null
  /** GitHub's `mergeable_state`: clean, dirty, blocked, unstable, ... */
  mergeable_state: string | null
  error: string | null
  detail: string | null
  synced_at: string | null
}

/** What a list row and the detail share. Commits are full hashes; times are UTC. */
export interface PullRequestBase {
  id: string
  repository: PullRequestRepo
  number: number
  state: PullRequestState
  title: string
  author: PullRequestAuthor | null
  head_branch: string
  base_branch: string
  opened_commit: string | null
  head_commit: string | null
  merge_base: string | null
  landed_commit: string | null
  branch_deleted_at: string | null
  closed_at: string | null
  closed_by: string | null
  merged_at: string | null
  created_at: string
  updated_at: string
  github: PullRequestGitHub | null
}

/** A list row: the base and the number of comments. The detail has no `comment_count`. */
export interface PullRequest extends PullRequestBase {
  comment_count: number
}

export interface PullRequestItem {
  item_number: number
  display_id: string
  title: string
  status: string
  /** The item of the opening session; it cannot be unlinked. */
  session_item: boolean
}

/** The pull request's session. `head` is what loom last reported for it, which can be ahead of the mirror's. */
export interface PullRequestSession {
  id: string
  title: string
  status: string
  ended_at: string | null
  head: string | null
}

export interface PullRequestDetail extends PullRequestBase {
  description: string
  items: PullRequestItem[]
  session: PullRequestSession | null
}

/** What the merge did to one linked item: moved to the workflow's merged status or not, and the action warnings of the move. */
export interface ItemMove {
  /** The item's display ID. */
  item: string
  /** The status key it was to move to; empty for an item that could not be read. */
  status: string
  /** The status's display name in the item's workflow, its own name when it has none; absent when the workflow lacks the status or `status` is empty. Show it in place of `status` when present. */
  status_name?: string
  moved: boolean
  /** Empty when moved; else `no_transition`, a keyed error's key (`sub_items_incomplete`) or `failed`. */
  reason: string
  warnings: WorkItemWarning[]
}

/** The merge's answer: the pull request as the detail has it, `land` (always null: GitHub merges, loom does not land) and the items' moves (empty when no workflow moves items on merge). */
export interface MergedPullRequest extends PullRequestDetail {
  land: null
  item_moves: ItemMove[]
}

export interface PullRequestEvent {
  id: string
  /**
   * opened, edited, closed, reopened, item_linked, item_unlinked, pushed, branch_deleted, github_opened (metadata
   * `number`, `adopted`) or merged (metadata `commit`, `base`, `already`). A merged, closed or reopened event's
   * metadata `via` is `weaver` or `github`; the worker records events with no actor.
   */
  event_type: string
  actor: PullRequestAuthor | null
  metadata: Record<string, unknown>
  created_at: string
}

export interface PullRequestComment {
  id: string
  author: PullRequestAuthor | null
  body: string
  edit_count: number
  created_at: string
  updated_at: string
}

export interface CompareCommit {
  hash: string
  author: string
  authored_at: string
  subject: string
}

export interface CompareRevision {
  /** Empty when the revision was given by hash. */
  ref: string
  commit: string
}

export interface PullRequestCompare {
  base: CompareRevision
  head: CompareRevision
  merge_base: string
  commits: CompareCommit[]
  commits_truncated: boolean
  files: PatchFile[]
  files_truncated: boolean
  synced_at: string | null
  /** The commits were already on the base branch, so the diff is empty. */
  already_in_base: boolean
  /** Whether a merged pull request's commit is on the mirror's base branch; null when it is not merged or the mirror cannot check. */
  landed_in_base: boolean | null
}

/** A session of an item that has a branch and a repository, as the Open dialog lists it. */
export interface OpenableSession {
  id: string
  title: string
  branch: string
  repository: { id: string; name: string }
  created_at: string
  ended_at: string | null
  /** The session's open pull request, which the dialog links to instead of opening another. */
  open_pull_request: { repository_id: string; number: number } | null
}

export interface PullRequestPage {
  data: PullRequest[]
  meta: { cursor: string; has_more: boolean }
}

export interface PullRequestFilter {
  state: PullRequestState | 'all'
  /** A repository ID. */
  repository?: string
}

export interface OpenPullRequestInput {
  session_id: string
  title: string
  description: string
}

export interface UpdatePullRequestInput {
  title?: string
  description?: string
}

/** `namespace` is the project's namespace slug when it is not the active one. */
const pullsPath = (projectKey: string, namespace?: string) => `${nsPrefix(namespace)}/projects/${projectKey}/pull-requests`
const pullPath = (projectKey: string, repoId: string, number: number) => `${pullsPath(projectKey)}/${repoId}/${number}`
const itemPullsPath = (projectKey: string, itemNumber: number, namespace?: string) =>
  `${nsPrefix(namespace)}/projects/${projectKey}/items/${itemNumber}/pull-requests`

export async function listPullRequests(projectKey: string, filter: PullRequestFilter, cursor?: string) {
  const params: Record<string, string> = { state: filter.state }
  if (filter.repository) params.repository = filter.repository
  if (cursor) params.cursor = cursor
  const res = await api.get<PullRequestPage>(pullsPath(projectKey), { params })
  return res.data
}

export async function getPullRequest(projectKey: string, repoId: string, number: number) {
  const res = await api.get<DataResponse<PullRequestDetail>>(pullPath(projectKey, repoId, number))
  return res.data.data
}

export async function openPullRequest(projectKey: string, body: OpenPullRequestInput, namespace?: string) {
  const res = await api.post<DataResponse<PullRequestDetail>>(pullsPath(projectKey, namespace), body)
  return res.data.data
}

export async function updatePullRequest(projectKey: string, repoId: string, number: number, body: UpdatePullRequestInput) {
  const res = await api.patch<DataResponse<PullRequestDetail>>(pullPath(projectKey, repoId, number), body)
  return res.data.data
}

export async function closePullRequest(projectKey: string, repoId: string, number: number) {
  const res = await api.post<DataResponse<PullRequestDetail>>(`${pullPath(projectKey, repoId, number)}/close`)
  return res.data.data
}

export async function reopenPullRequest(projectKey: string, repoId: string, number: number) {
  const res = await api.post<DataResponse<PullRequestDetail>>(`${pullPath(projectKey, repoId, number)}/reopen`)
  return res.data.data
}

/** Merges the pull request on GitHub; `head` is the full commit the page reviewed. */
export async function mergePullRequest(projectKey: string, repoId: string, number: number, head: string) {
  const res = await api.post<DataResponse<MergedPullRequest>>(`${pullPath(projectKey, repoId, number)}/merge`, { head })
  return res.data.data
}

/** Clears the stored GitHub error and asks for the branch to be sent and the pull request synced again; answers 202 with the pull request. */
export async function retryPullRequestGitHub(projectKey: string, repoId: string, number: number) {
  const res = await api.post<DataResponse<PullRequestDetail>>(`${pullPath(projectKey, repoId, number)}/github/retry`)
  return res.data.data
}

export async function getPullRequestCompare(projectKey: string, repoId: string, number: number) {
  const res = await api.get<DataResponse<PullRequestCompare>>(`${pullPath(projectKey, repoId, number)}/compare`)
  return res.data.data
}

export async function listPullRequestEvents(projectKey: string, repoId: string, number: number) {
  const res = await api.get<DataResponse<PullRequestEvent[]>>(`${pullPath(projectKey, repoId, number)}/events`)
  return res.data.data
}

export async function listPullRequestComments(projectKey: string, repoId: string, number: number) {
  const res = await api.get<DataResponse<PullRequestComment[]>>(`${pullPath(projectKey, repoId, number)}/comments`)
  return res.data.data
}

export async function createPullRequestComment(projectKey: string, repoId: string, number: number, body: string) {
  const res = await api.post<DataResponse<PullRequestComment>>(`${pullPath(projectKey, repoId, number)}/comments`, { body })
  return res.data.data
}

export async function updatePullRequestComment(
  projectKey: string,
  repoId: string,
  number: number,
  commentId: string,
  body: string,
) {
  const res = await api.patch<DataResponse<PullRequestComment>>(
    `${pullPath(projectKey, repoId, number)}/comments/${commentId}`,
    { body },
  )
  return res.data.data
}

export async function deletePullRequestComment(projectKey: string, repoId: string, number: number, commentId: string) {
  await api.delete(`${pullPath(projectKey, repoId, number)}/comments/${commentId}`)
}

/** Answers the pull request with its items. */
export async function linkPullRequestItem(projectKey: string, repoId: string, number: number, itemNumber: number) {
  const res = await api.post<DataResponse<PullRequestDetail>>(`${pullPath(projectKey, repoId, number)}/items`, {
    item_number: itemNumber,
  })
  return res.data.data
}

export async function unlinkPullRequestItem(projectKey: string, repoId: string, number: number, itemNumber: number) {
  await api.delete(`${pullPath(projectKey, repoId, number)}/items/${itemNumber}`)
}

export async function listItemPullRequests(projectKey: string, itemNumber: number) {
  const res = await api.get<DataResponse<PullRequest[]>>(itemPullsPath(projectKey, itemNumber))
  return res.data.data
}

export async function listOpenableSessions(projectKey: string, itemNumber: number, namespace?: string) {
  const res = await api.get<DataResponse<OpenableSession[]>>(`${itemPullsPath(projectKey, itemNumber, namespace)}/sessions`)
  return res.data.data
}
