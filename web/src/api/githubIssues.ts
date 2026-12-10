import { api, nsPrefix } from './client'

interface DataResponse<T> {
  data: T
}

export type IssueState = 'open' | 'closed'
export type IssueStateFilter = IssueState | 'all'
export type IssueSyncStatus = 'pending' | 'syncing' | 'ok' | 'error'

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
}

export interface IssuePage {
  data: GitHubIssue[]
  meta: { cursor: string; has_more: boolean }
}

const issuesPath = (projectKey: string) => `${nsPrefix()}/projects/${projectKey}/issues`

function filterParams(filter: IssueFilter, cursor?: string) {
  const params: Record<string, string> = {}
  if (filter.state) params.state = filter.state
  if (filter.repository) params.repository = filter.repository
  if (filter.label) params.label = filter.label
  if (filter.assignee) params.assignee = filter.assignee
  if (filter.q) params.q = filter.q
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
