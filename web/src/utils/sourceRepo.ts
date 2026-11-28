import type { SourceRepo } from '@/api/repositories'

/** True while any repository waits for the worker's first or a requested sync. */
export function hasPendingSync(repos: Pick<SourceRepo, 'sync_status'>[]): boolean {
  return repos.some((r) => r.sync_status === 'pending')
}

/** The i18n key for a failed sync's error (`errors.<key>`), or null. */
export function syncErrorI18nKey(repo: Pick<SourceRepo, 'sync_status' | 'sync_error'>): string | null {
  return repo.sync_status === 'error' && repo.sync_error ? `errors.${repo.sync_error}` : null
}

/** Candidates not in `exclude`, sorted by name: the options of a repository picker. */
export function selectableRepos<T extends Pick<SourceRepo, 'id' | 'name'>>(
  candidates: T[],
  exclude: Pick<SourceRepo, 'id'>[],
): T[] {
  const taken = new Set(exclude.map((r) => r.id))
  return candidates
    .filter((r) => !taken.has(r.id))
    .sort((x, y) => x.name.localeCompare(y.name, undefined, { sensitivity: 'base' }))
}

/**
 * The URL to put in an href. The API normalizes repository URLs to https,
 * but they are user input, so anything that is not http(s) becomes '#'.
 */
export function safeRepoHref(url: string): string {
  return /^https?:\/\//i.test(url) ? url : '#'
}

/** The host (with port) of a repository URL, or '' when it does not parse. */
export function repoHost(url: string): string {
  try {
    return new URL(url).host
  } catch {
    return ''
  }
}
