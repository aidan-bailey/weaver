/**
 * GitHub issues as `/search` returns them, for the command palette and the `@` dialog.
 *
 * An issue's title is a stranger's text: it is drawn as text, and never goes into what `@` inserts.
 *
 * Stays free of `@/api/client` so Vitest can import it.
 */
import type { SearchResult } from '@/api/search'
import type { IssueRepo, IssueState } from '@/api/githubIssues'
import { issuePagePath, issueRef, mergeIssueRepos } from '@/utils/githubIssues'
import { toUrlSegment } from '@/utils/namespaceUrl'

export interface IssueHit {
  repository: IssueRepo
  number: number
  title: string
  state: IssueState
}

/** The issue a result holds, or null when a field is missing or the result is of another type. */
export function issueHit(result: SearchResult): IssueHit | null {
  const { repository_id: id, repository_name: name, issue_number: number, status } = result
  if (result.entity_type !== 'github_issue' || !id || !name || !number) return null
  if (status !== 'open' && status !== 'closed') return null
  return {
    repository: { id, name, full_name: result.repository_full_name ?? null },
    number,
    title: result.snippet,
    state: status,
  }
}

/** The issue's page in the result's own project and namespace, or null when the result can't name it. */
export function issueResultPath(result: SearchResult): string | null {
  const hit = issueHit(result)
  if (!hit || !result.project_key) return null
  const projectBase = `/${toUrlSegment(result.namespace_slug ?? 'default')}/projects/${result.project_key}`
  return issuePagePath(projectBase, hit.repository.id, hit.number)
}

/** The repositories of the issues among `results`: what their references must be told apart over. */
export function resultIssueRepos(results: readonly SearchResult[]): IssueRepo[] {
  return results.flatMap((result) => issueHit(result)?.repository ?? [])
}

// What would end the link's text, or the table cell around it, or be read as Markdown inside it.
const LINK_TEXT_SPECIALS = /[\\[\]`*<~|]/g

/**
 * What `@` inserts for an issue: `[weaver#214](<path>)`, or `''` for a result that is no issue.
 * The path is under `current.base` when the project being written in uses the repository, else the
 * result's. Repository names clash over `current.repos` and `shown`. A run of whitespace in the
 * reference becomes one space: a line break in a repository's name would end the link's text.
 */
export function issueMentionLink(
  result: SearchResult,
  current: { base: string; repos: IssueRepo[] } | null,
  shown: IssueRepo[],
): string {
  const hit = issueHit(result)
  if (!hit) return ''
  const path = current?.repos.some((repo) => repo.id === hit.repository.id)
    ? issuePagePath(current.base, hit.repository.id, hit.number)
    : issueResultPath(result)
  if (!path) return ''
  const reference = issueRef(hit, mergeIssueRepos(current?.repos ?? [], shown))
  return `[${reference.replace(/\s+/g, ' ').replace(LINK_TEXT_SPECIALS, '\\$&')}](${path})`
}
