import type { SourceRepo, UpdateRepoInput } from '@/api/repositories'

/** What the edit form holds. */
export interface RepositoryFormValues {
  name: string
  token: string
  clearToken: boolean
  /** The chosen loom workspace; '' means none. */
  loomWorkspace: string
  codeIntelligence: boolean
  codeGraph: boolean
}

/** Which optional controls the form shows; a hidden control's field is never sent. */
export interface RepositoryFormVisibility {
  loom: boolean
  codeIntelligence: boolean
  codeGraph: boolean
}

/** The PATCH body for an edit: only what differs from `repo` (or, for the token, what was typed). */
export function buildUpdateRepoInput(repo: SourceRepo, form: RepositoryFormValues, show: RepositoryFormVisibility): UpdateRepoInput {
  const input: UpdateRepoInput = {}
  if (form.name.trim() !== repo.name) input.name = form.name.trim()
  if (form.clearToken) input.token = ''
  else if (form.token.trim()) input.token = form.token.trim()
  if (show.loom && form.loomWorkspace !== (repo.loom_workspace ?? '')) {
    input.loom_workspace = form.loomWorkspace === '' ? null : form.loomWorkspace
  }
  if (show.codeIntelligence && form.codeIntelligence !== repo.code_intelligence) {
    input.code_intelligence = form.codeIntelligence
  }
  if (show.codeGraph && form.codeGraph !== repo.code_graph) {
    input.code_graph = form.codeGraph
  }
  return input
}
