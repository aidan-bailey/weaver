import type { PatchFile } from '@/api/loomTypes'

/**
 * patchFileKeys is one key per file, in order: its path and the count of earlier files with that path, so two files
 * that share a path (a delete and an add of one name, as when a symlink becomes a file) stay distinct rows. A key
 * does not change when a later file is added. The parts are joined by a NUL, which no path holds, so a key is for
 * a React key or a Set only: never put one in a DOM id or attribute.
 */
export function patchFileKeys(files: PatchFile[]): string[] {
  const seen = new Map<string, number>()
  return files.map((file) => {
    const n = seen.get(file.path) ?? 0
    seen.set(file.path, n + 1)
    return `${file.path}\u0000${n}`
  })
}

/** initialOpenKeys is the keys open when a patch first shows: a lone file opens, several start closed. */
export function initialOpenKeys(files: PatchFile[]): Set<string> {
  return files.length === 1 ? new Set(patchFileKeys(files)) : new Set()
}
