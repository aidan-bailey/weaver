// Pure helpers for the repository code viewer: URLs, paths, entry ordering and
// markdown link resolution. Client-free (no `@/api/client`), so Vitest can import it.

export type RepoEntryType = 'file' | 'dir' | 'symlink' | 'submodule'
export interface RepoTreeEntry { path: string; type: RepoEntryType; size?: number }
export type ViewerMode = 'tree' | 'blob'

const encodePath = (path: string) => path.split('/').map(encodeURIComponent).join('/')

/** The viewer URL for a folder or file. The root folder has no `/tree` segment. */
export function repoViewerPath(base: string, mode: ViewerMode, path: string, ref?: string | null, line?: number | null): string {
  let url = base
  if (path !== '' || mode === 'blob') url += `/${mode}/${encodePath(path)}`
  if (ref) url += `?ref=${encodeURIComponent(ref)}`
  if (line) url += `#L${line}`
  return url
}

/**
 * The mode the address should be in when it names the wrong kind of thing, or null when it is right.
 * `entries` is the listing the tree read returned for `path`; `errorKey` is the file read's error key in blob mode.
 * A file in tree mode lists as that one non-folder entry; a folder in blob mode fails `path_not_found` and lists
 * entries that don't include the path itself.
 */
export function wrongModeTarget(
  mode: ViewerMode,
  path: string,
  entries: RepoTreeEntry[],
  errorKey: string | undefined,
): ViewerMode | null {
  if (mode === 'tree') {
    const only = entries.length === 1 ? entries[0] : undefined
    return only && only.path === path && only.type !== 'dir' ? 'blob' : null
  }
  return errorKey === 'path_not_found' && !entries.some((e) => e.path === path) ? 'tree' : null
}

/** Parses the router splat (already decoded by react-router) into a mode and path. */
export function parseViewerSplat(splat: string): { mode: ViewerMode; path: string } | null {
  const s = splat.endsWith('/') ? splat.slice(0, -1) : splat
  if (s === '') return { mode: 'tree', path: '' }
  const slash = s.indexOf('/')
  const head = slash < 0 ? s : s.slice(0, slash)
  const rest = slash < 0 ? '' : s.slice(slash + 1)
  if (head === 'tree') return { mode: 'tree', path: rest }
  if (head === 'blob' && rest !== '') return { mode: 'blob', path: rest }
  return null
}

export function parseLineHash(hash: string): number | null {
  const m = /^#L(\d+)$/.exec(hash)
  if (!m) return null
  const n = Number(m[1])
  return n > 0 ? n : null
}

export function entryName(path: string): string {
  return path.slice(path.lastIndexOf('/') + 1)
}

export function parentPath(path: string): string {
  const i = path.lastIndexOf('/')
  return i < 0 ? '' : path.slice(0, i)
}

export function breadcrumbs(path: string): { name: string; path: string }[] {
  if (path === '') return []
  const parts = path.split('/')
  return parts.map((name, i) => ({ name, path: parts.slice(0, i + 1).join('/') }))
}

/** Every folder above a path, root first: `a/b/c.go` gives `['', 'a', 'a/b']`. */
export function ancestorPaths(path: string): string[] {
  const parts = path === '' ? [] : path.split('/').slice(0, -1)
  return ['', ...parts.map((_, i) => parts.slice(0, i + 1).join('/'))]
}

/** Directories first, then everything else; each group ordered by name, ignoring case. */
export function sortEntries(entries: RepoTreeEntry[]): RepoTreeEntry[] {
  const rank = (e: RepoTreeEntry) => (e.type === 'dir' ? 0 : 1)
  return [...entries].sort((a, b) =>
    rank(a) - rank(b) ||
    entryName(a.path).localeCompare(entryName(b.path), undefined, { sensitivity: 'base' }))
}

const README_RE = /^readme(\.(md|markdown))?$/i

export function findReadme(entries: RepoTreeEntry[]): RepoTreeEntry | undefined {
  const rank = (e: RepoTreeEntry) => {
    const name = entryName(e.path).toLowerCase()
    return name.endsWith('.md') ? 0 : name.endsWith('.markdown') ? 1 : 2
  }
  return entries
    .filter((e) => (e.type === 'file' || e.type === 'symlink') && README_RE.test(entryName(e.path)))
    .sort((a, b) => rank(a) - rank(b))[0]
}

export function isMarkdownPath(path: string): boolean {
  return /\.(md|markdown)$/i.test(path)
}

export type RepoLink =
  | { kind: 'external'; href: string }
  | { kind: 'anchor'; href: string }
  | { kind: 'repo'; path: string; line: number | null }

function decode(s: string): string {
  try {
    return decodeURIComponent(s)
  } catch {
    return s
  }
}

/** Classifies a link found in a repository markdown file and resolves a relative one against `fromDir`. */
export function resolveRepoLink(href: string, fromDir: string): RepoLink {
  if (/^[a-z][a-z0-9+.-]*:/i.test(href) || href.startsWith('//')) return { kind: 'external', href }
  if (href.startsWith('#')) return { kind: 'anchor', href }

  let rest = href
  let line: number | null = null
  const hash = rest.indexOf('#')
  if (hash >= 0) {
    line = parseLineHash(rest.slice(hash))
    rest = rest.slice(0, hash)
  }
  const query = rest.indexOf('?')
  if (query >= 0) rest = rest.slice(0, query)

  const rooted = rest.startsWith('/')
  const segments: string[] = rooted || fromDir === '' ? [] : fromDir.split('/')
  for (const raw of rest.split('/')) {
    const seg = decode(raw)
    if (seg === '' || seg === '.') continue
    if (seg === '..') segments.pop()
    else segments.push(seg)
  }
  return { kind: 'repo', path: segments.join('/'), line }
}
