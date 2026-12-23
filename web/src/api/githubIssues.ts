import { api, nsPrefix } from './client'

interface DataResponse<T> {
  data: T
}

export type IssueState = 'open' | 'closed'
export type IssueStateFilter = IssueState | 'all'
export type IssueSyncStatus = 'pending' | 'syncing' | 'ok' | 'error'
/** How far the project's linked items are; `none` when no item counts. The API works it out. */
export type IssueWork = 'none' | 'todo' | 'in_progress' | 'done'

/** The catalog repository an issue was copied from. */
export interface IssueRepo {
  id: string
  name: string
  full_name: string | null
}

export interface IssueUser {
  login: string
  avatar_url: string
}

export interface IssueLabel {
  name: string
  /** Six hex digits with no leading `#`. Validate before using it as a style. */
  color: string
}

/** A work item of this project linked to an issue. */
export interface IssueItem {
  display_id: string
  item_number: number
  title: string
  status: string
  /** `''` when the item's workflow lacks its status. */
  status_category: string
}

export interface GitHubIssue {
  id: string
  repository: IssueRepo
  number: number
  title: string
  state: IssueState
  state_reason: string | null
  author: IssueUser
  labels: IssueLabel[]
  assignees: IssueUser[]
  milestone: string | null
  comment_count: number
  html_url: string
  created_at: string
  updated_at: string
  closed_at: string | null
  work: IssueWork
  items: IssueItem[]
}

export interface GitHubIssueComment {
  id: string
  author: IssueUser
  body: string
  html_url: string
  created_at: string
  updated_at: string
}

export interface GitHubIssueDetail extends GitHubIssue {
  body: string
  comments: GitHubIssueComment[]
}

/**
 * A work item's link to an issue. When the issue's repository is not assigned to the item's project
 * (`assigned` false), its title, state, html_url and updated_at are null and it has no labels.
 */
export interface ItemIssue {
  id: string
  repository: IssueRepo
  number: number
  title: string | null
  state: IssueState | null
  state_reason: string | null
  labels: IssueLabel[]
  html_url: string | null
  updated_at: string | null
  assigned: boolean
  linked_by: string | null
  linked_at: string
}

/** One repository's issue sync. `error` is an error key (translate as `errors.<key>`). */
export interface IssueSync {
  status: IssueSyncStatus
  error: string | null
  last_synced_at: string | null
  caught_up: boolean
}

export interface IssueSummaryRepo extends IssueRepo {
  sync: IssueSync
}

export interface IssueSummary {
  /** False while an administrator has turned issue sync off. */
  sync_enabled: boolean
  counts: { open: number; closed: number }
  work_counts: Record<IssueWork, number>
  repositories: IssueSummaryRepo[]
}

export interface IssueFilterOptions {
  labels: IssueLabel[]
  assignees: IssueUser[]
}

/** `state` absent means open. */
export interface IssueFilter {
  state?: IssueStateFilter
  repository?: string
  label?: string
  assignee?: string
  q?: string
  work?: IssueWork
}

export interface IssuePage {
  data: GitHubIssue[]
  meta: { cursor: string; has_more: boolean }
}

const issuesPath = (projectKey: string) => `${nsPrefix()}/projects/${projectKey}/issues`

const itemIssuesPath = (projectKey: string, itemNumber: number) =>
  `${nsPrefix()}/projects/${projectKey}/items/${itemNumber}/issues`

function filterParams(filter: IssueFilter, cursor?: string) {
  const params: Record<string, string> = {}
  if (filter.state) params.state = filter.state
  if (filter.repository) params.repository = filter.repository
  if (filter.label) params.label = filter.label
  if (filter.assignee) params.assignee = filter.assignee
  if (filter.q) params.q = filter.q
  if (filter.work) params.work = filter.work
  if (cursor) params.cursor = cursor
  return params
}

export async function listIssues(projectKey: string, filter: IssueFilter, cursor?: string) {
  const res = await api.get<IssuePage>(issuesPath(projectKey), { params: filterParams(filter, cursor) })
  return res.data
}

export async function getIssueSummary(projectKey: string, filter: IssueFilter) {
  const res = await api.get<DataResponse<IssueSummary>>(`${issuesPath(projectKey)}/summary`, { params: filterParams(filter) })
  return res.data.data
}

export async function getIssueFilterOptions(projectKey: string, repository?: string) {
  const res = await api.get<DataResponse<IssueFilterOptions>>(`${issuesPath(projectKey)}/filters`, {
    params: repository ? { repository } : {},
  })
  return res.data.data
}

export async function getIssue(projectKey: string, repoId: string, number: number) {
  const res = await api.get<DataResponse<GitHubIssueDetail>>(`${issuesPath(projectKey)}/${repoId}/${number}`)
  return res.data.data
}

export async function requestIssueSync(projectKey: string) {
  const res = await api.post<DataResponse<{ requested: number }>>(`${issuesPath(projectKey)}/sync`)
  return res.data.data
}

export async function listItemIssues(projectKey: string, itemNumber: number) {
  const res = await api.get<DataResponse<ItemIssue[]>>(itemIssuesPath(projectKey, itemNumber))
  return res.data.data
}

export async function linkItemIssue(projectKey: string, itemNumber: number, ref: { repository_id: string; number: number }) {
  const res = await api.post<DataResponse<ItemIssue>>(itemIssuesPath(projectKey, itemNumber), ref)
  return res.data.data
}

export async function unlinkItemIssue(projectKey: string, itemNumber: number, repoId: string, number: number) {
  await api.delete(`${itemIssuesPath(projectKey, itemNumber)}/${repoId}/${number}`)
}
