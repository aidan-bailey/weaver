import type { RepoMirror, SourceRepo } from '@/api/repositories'

/**
 * True while any repository waits for the worker's first or a requested
 * metadata sync, or its mirror waits for or runs a sync.
 */
export function hasPendingSync(repos: Pick<SourceRepo, 'sync_status' | 'mirror'>[]): boolean {
  return repos.some(
    (r) => r.sync_status === 'pending' || r.mirror?.status === 'pending' || r.mirror?.status === 'syncing',
  )
}

/**
 * What a repository's Sync button does: refresh a GitHub repository's
 * metadata (which also queues a mirror sync), or sync the mirror of a generic
 * repository some project uses. null hides the button. busy disables it while
 * the requested sync has not started yet.
 */
export function repoSyncAction(
  repo: Pick<SourceRepo, 'provider' | 'sync_status' | 'mirror'>,
): { kind: 'metadata' | 'mirror'; busy: boolean } | null {
  if (repo.provider === 'github') return { kind: 'metadata', busy: repo.sync_status === 'pending' }
  if (repo.mirror && repo.mirror.status !== 'none') return { kind: 'mirror', busy: repo.mirror.status === 'pending' }
  return null
}

/** The i18n key for a failed mirror sync's error (`errors.<key>`), or null. */
export function mirrorErrorI18nKey(m: Pick<RepoMirror, 'status' | 'error'>): string | null {
  return m.status === 'error' && m.error ? `errors.${m.error}` : null
}

/** The i18n key for a failed sync's error (`errors.<key>`), or null. */
/**
 * The URL to clone the repository from, or null when there is none to show:
 * Weaver hosts no copies, or the repository has no copy yet (no project links
 * it, so its mirror status is 'none').
 */
export function cloneUrlToShow(repo: Pick<SourceRepo, 'clone_url' | 'mirror'>): string | null {
  if (!repo.clone_url || !repo.mirror || repo.mirror.status === 'none') return null
  return repo.clone_url
}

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

/** The ids to link and unlink to turn the `current` selection into `next`. */
export function diffRepoSelection(current: string[], next: string[]): { link: string[]; unlink: string[] } {
  const before = new Set(current)
  const after = new Set(next)
  return {
    link: next.filter((id) => !before.has(id)),
    unlink: current.filter((id) => !after.has(id)),
  }
}

/**
 * The options of an item's repository select: the project's assigned repositories
 * plus any linked ones the project no longer holds, so every link stays visible
 * and removable. Sorted by name.
 */
export function itemRepoOptions<T extends Pick<SourceRepo, 'id' | 'name'>>(assigned: T[], linked: T[]): T[] {
  const byId = new Map<string, T>()
  for (const r of [...assigned, ...linked]) byId.set(r.id, r)
  return selectableRepos([...byId.values()], [])
}
