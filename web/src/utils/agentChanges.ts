import type { Patch, PatchFile, Session } from '@/api/loomTypes'
import { namespacedKey } from '@/utils/namespacedKey'

/**
 * Helpers for the Agents workspace's Changes view. They read loom's Patch (loom docs/specs/web-api.md) and are
 * client-free: types come from `@/api/*`, never `@/api/client`, so a test can import them without a network layer.
 * Loom sends null for an empty slice (files, hunks, lines, cut); every helper here reads null as empty.
 */

/**
 * agentDiffQueryKey is the key of one session's diff. Like the mockup's key it is rooted outside `projects` and
 * outside the session view's key, so the broad invalidations under `projects` never refetch a large diff.
 */
export function agentDiffQueryKey(projectKey: string, itemNumber: number, namespace?: string): unknown[] {
  return namespacedKey(['agent-diff', projectKey, itemNumber], namespace)
}

/** splitPath splits a path into its file name and its directory, which ends in a slash ('./' for a root file). */
export function splitPath(path: string): { name: string; dir: string } {
  const at = path.lastIndexOf('/')
  if (at < 0) return { name: path, dir: './' }
  return { name: path.slice(at + 1), dir: path.slice(0, at + 1) }
}

/** fileSubline is the line under a file's name: where a renamed or copied file came from, else its directory. */
export function fileSubline(file: PatchFile): { kind: 'from'; path: string } | { kind: 'dir'; dir: string } {
  if ((file.status === 'R' || file.status === 'C') && file.old_path) return { kind: 'from', path: file.old_path }
  return { kind: 'dir', dir: splitPath(file.path).dir }
}

/** What stands in for a file's hunks when there is nothing to draw. */
export type FileNote =
  | { kind: 'lines'; lines: number }
  | { kind: 'budget' }
  | { kind: 'other'; reason: string }
  | { kind: 'binary' }
  | { kind: 'empty' }

/** fileNote is why a file shows no hunks, or null when it has some. An `omitted` reason wins over `binary`. */
export function fileNote(file: PatchFile): FileNote | null {
  if (file.omitted === 'lines') return { kind: 'lines', lines: file.added + file.removed }
  if (file.omitted === 'budget') return { kind: 'budget' }
  if (file.omitted) return { kind: 'other', reason: file.omitted }
  if (file.binary) return { kind: 'binary' }
  if (!file.hunks || file.hunks.length === 0) return { kind: 'empty' }
  return null
}

/** patchTotals sums a patch's files; null files are none. */
export function patchTotals(files: PatchFile[] | null): { files: number; added: number; removed: number } {
  const list = files ?? []
  return {
    files: list.length,
    added: list.reduce((n, f) => n + f.added, 0),
    removed: list.reduce((n, f) => n + f.removed, 0),
  }
}

export type LineKind = 'add' | 'del' | 'meta' | 'context'

/** lineKind reads a diff line's kind from its first character. */
export function lineKind(line: string): LineKind {
  switch (line[0]) {
    case '+': return 'add'
    case '-': return 'del'
    case '\\': return 'meta'
    default: return 'context'
  }
}

/** hunkHeaderParts splits a hunk header into its range ('@@ -1,2 +1,3 @@') and the section heading after it, or null. */
export function hunkHeaderParts(header: string): { range: string; rest: string } | null {
  const m = /^(@@[^@]*@@)([\s\S]*)$/.exec(header)
  return m ? { range: m[1], rest: m[2] } : null
}

const STATUS_KEYS: Record<string, string> = {
  A: 'agentChanges.status.added',
  M: 'agentChanges.status.modified',
  D: 'agentChanges.status.deleted',
  R: 'agentChanges.status.renamed',
  C: 'agentChanges.status.copied',
}

/** statusKey is the i18n key naming a status letter, or null for a letter this build does not know. */
export function statusKey(status: string): string | null {
  return Object.prototype.hasOwnProperty.call(STATUS_KEYS, status) ? STATUS_KEYS[status] : null
}

/** shortBase is the first seven characters of a commit hash. */
export function shortBase(base: string): string {
  return base.slice(0, 7)
}

/** PatchScope is what a patch's files are against: only what isn't committed, on the head, or all the work since the base. SHAs are short, '' when unknown. */
export type PatchScope = { kind: 'uncommitted'; head: string } | { kind: 'base'; base: string }

/** patchScope reads a patch's scope: an answer against the head is the uncommitted view; one without `against` is an older loom's diff against the base. */
export function patchScope(patch: Patch): PatchScope {
  return patch.against === 'head' ? { kind: 'uncommitted', head: shortBase(patch.head ?? '') } : { kind: 'base', base: shortBase(patch.base) }
}

/** initialOpenFiles is the files open when a patch first shows: a lone file opens, several start closed. */
export function initialOpenFiles(patch: Patch): Set<string> {
  const files = patch.files ?? []
  return files.length === 1 ? new Set([files[0].path]) : new Set()
}

/** DiffSignal is what of a session's state says its diff may have changed. */
export interface DiffSignal {
  status: string
  added: number
  removed: number
  /** The branch's head; '' while unknown or from an older loom. */
  head: string
}

/** diffSignal reads the signal from a loom session; an older loom with no `diff` counts as 0 and 0, and with no `head` as ''. */
export function diffSignal(loom: Session): DiffSignal {
  return { status: loom.status, added: loom.diff?.added ?? 0, removed: loom.diff?.removed ?? 0, head: loom.head ?? '' }
}

/**
 * diffReadDue says whether the diff should be read again: a count changed, the head moved (a commit empties the
 * uncommitted view and leaves the counts against the base as they were), or a running session stopped. With no
 * previous signal it is false, because the mount read is the query's own.
 */
export function diffReadDue(prev: DiffSignal | null, next: DiffSignal): boolean {
  if (!prev) return false
  if (prev.added !== next.added || prev.removed !== next.removed) return true
  if (prev.head !== next.head) return true
  return prev.status === 'Running' && next.status !== 'Running'
}
