// Resolves a relative link inside a memory file to another memory file. Client-free for Vitest.
import { validateMemoryPath } from './memoryPath'

function decode(s: string): string {
  try {
    return decodeURIComponent(s)
  } catch {
    return s
  }
}

/**
 * The memory path a markdown `href` in the file at `currentPath` points to, or null when it
 * isn't a link to a storable memory file: an absolute URL, an anchor, a rooted path, a link that
 * climbs out of the memory root, a non-`.md` target, or MEMORY.md (the index isn't a stored file).
 * A `?query` or `#fragment` on the target is dropped.
 */
export function resolveMemoryLink(currentPath: string, href: string): string | null {
  if (/^[a-z][a-z0-9+.-]*:/i.test(href) || href.startsWith('//') || href.startsWith('#') || href.startsWith('/')) {
    return null
  }
  const target = href.split('#')[0].split('?')[0]
  if (target === '') return null

  const segments = currentPath.split('/').slice(0, -1)
  for (const raw of target.split('/')) {
    const seg = decode(raw)
    if (seg === '' || seg === '.') continue
    if (seg === '..') {
      if (segments.length === 0) return null
      segments.pop()
    } else {
      segments.push(seg)
    }
  }
  const resolved = segments.join('/')
  return validateMemoryPath(resolved) === null ? resolved : null
}
