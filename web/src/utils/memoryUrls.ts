// URLs of the memories page. Client-free so a Vitest suite can import it.

/**
 * The address of the memories page under a repository's base path (`/p/x/repositories/<id>`):
 * `path` is the memory path ('' for the root), each segment encoded and the slashes kept;
 * `params` become the query string, with empty values dropped.
 */
export function memoriesPath(base: string, path: string, params: Record<string, string> = {}): string {
  const segments = path === '' ? '' : `/${path.split('/').map(encodeURIComponent).join('/')}`
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value !== '') query.set(key, value)
  }
  const qs = query.toString()
  return `${base}/memories${segments}${qs ? `?${qs}` : ''}`
}
