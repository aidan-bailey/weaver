import { api } from './client'
import { scopeParams, type GlobalPage, type GlobalScope } from './global'

// The CI endpoints sit at the top of /api/v1, outside any namespace, so they
// are called without `nsPrefix()`. The namespace and project come from the scope.

interface DataResponse<T> {
  data: T
}

/** `other` is a state the server reports but does not filter on. */
export type CIState = 'running' | 'succeeded' | 'failed' | 'cancelled' | 'other'

/** The catalog repository a run belongs to, with its namespace. */
export interface CIRepo {
  id: string
  name: string
  full_name: string | null
  default_branch: string | null
  namespace_slug: string
  namespace_name: string
}

export interface CIRun {
  repository: CIRepo
  /** GitHub's run ID: past 32 bits, exact as a JSON number. */
  run_id: number
  name: string
  title: string
  run_number: number
  run_attempt: number
  event: string
  status: string
  conclusion: string | null
  state: CIState
  head_branch: string | null
  head_sha: string
  actor: { login: string; avatar_url: string | null } | null
  html_url: string
  created_at: string
  started_at: string | null
  updated_at: string
  /** Names of the jobs that failed; meaningful once `jobs_read`. */
  failed_jobs: string[]
  jobs_read: boolean
}

/** One repository's CI sync. `error` is an error key (translate as `errors.<key>`). */
export interface CISync {
  status: 'pending' | 'syncing' | 'ok' | 'error'
  error: string | null
  caught_up: boolean
  anonymous: boolean
  active: boolean
  last_synced_at: string | null
  changed_at: string | null
}

export interface CISummaryRepo {
  repository: CIRepo
  sync: CISync
  /** The default branch's latest run of each workflow. */
  gate: CIRun[]
}

export interface CISummary {
  repositories: CISummaryRepo[]
  /** False while an administrator has turned CI sync off. */
  sync_enabled: boolean
}

export interface CIStep {
  number: number
  name: string
  status: string
  conclusion: string | null
  state: CIState
  started_at: string | null
  completed_at: string | null
}

export interface CIJob {
  job_id: number
  name: string
  status: string
  conclusion: string | null
  state: CIState
  started_at: string | null
  completed_at: string | null
  html_url: string
  steps: CIStep[]
  log: {
    state: 'none' | 'pending' | 'stored' | 'gone' | 'too_large' | 'needs_credential'
    excerpt: string | null
    truncated: boolean
  }
}

export interface CIRunDetail extends CIRun {
  jobs: CIJob[]
}

/** The list's filters; `state` is the ones the server filters on, so not `other`. */
export interface CIFilter {
  repository?: string
  branch?: string
  state?: Exclude<CIState, 'other'>
}

export async function listCIRuns(scope: GlobalScope, filter: CIFilter, cursor?: string): Promise<GlobalPage<CIRun>> {
  const params = scopeParams(scope)
  if (filter.repository) params.set('repository', filter.repository)
  if (filter.branch) params.set('branch', filter.branch)
  if (filter.state) params.set('state', filter.state)
  if (cursor) params.set('cursor', cursor)
  const res = await api.get<GlobalPage<CIRun>>('/ci-runs', { params })
  return res.data
}

export async function getCISummary(scope: GlobalScope, repository?: string): Promise<CISummary> {
  const params = scopeParams(scope)
  if (repository) params.set('repository', repository)
  const res = await api.get<DataResponse<CISummary>>('/ci-runs/summary', { params })
  return res.data.data
}

export async function getCIRun(repoId: string, runId: number): Promise<CIRunDetail> {
  const res = await api.get<DataResponse<CIRunDetail>>(`/ci-runs/${repoId}/${runId}`)
  return res.data.data
}

/** Asks for a sync of every repository in the scope; `queued` is how many were queued. */
export async function requestCISync(scope: GlobalScope): Promise<{ queued: number }> {
  const res = await api.post<DataResponse<{ queued: number }>>('/ci-runs/sync', null, { params: scopeParams(scope) })
  return res.data.data
}
