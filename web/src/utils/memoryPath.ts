// Mirrors validateMemoryPath in api/internal/service/memory_rules.go, so the
// memory page refuses a path with the same key the server would.

export const MEMORY_MAX_CONTENT_BYTES = 262144

const MAX_PATH_BYTES = 255
const MAX_SEGMENTS = 4
const SEGMENT = /^[A-Za-z0-9_][A-Za-z0-9._-]*$/

export function utf8ByteLength(s: string): number {
  return new TextEncoder().encode(s).length
}

/** The error key the server returns for a path it refuses, or null for a storable one. */
export function validateMemoryPath(p: string): 'memory_path_invalid' | 'memory_index_not_storable' | null {
  if (p.toLowerCase() === 'memory.md') return 'memory_index_not_storable'
  if (p === '' || utf8ByteLength(p) > MAX_PATH_BYTES || !p.endsWith('.md')) return 'memory_path_invalid'
  const segments = p.split('/')
  if (segments.length > MAX_SEGMENTS) return 'memory_path_invalid'
  if (!segments.every((s) => SEGMENT.test(s))) return 'memory_path_invalid'
  return null
}

/**
 * Whether writing `p` would make a file and a directory share a name:
 * `parent_is_file` when a proper prefix directory of `p` is itself a live file,
 * `is_directory` when live files sit under `p` as a directory.
 */
export function memoryPathConflict(p: string, livePaths: readonly string[]): 'parent_is_file' | 'is_directory' | null {
  const segments = p.split('/')
  for (let i = 1; i < segments.length; i++) {
    if (livePaths.includes(segments.slice(0, i).join('/'))) return 'parent_is_file'
  }
  if (livePaths.some((l) => l.startsWith(p + '/'))) return 'is_directory'
  return null
}

export function isLivePath(p: string, livePaths: readonly string[]): boolean {
  return livePaths.includes(p)
}
