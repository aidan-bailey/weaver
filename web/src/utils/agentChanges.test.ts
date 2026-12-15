import { describe, it, expect } from 'vitest'
import type { Patch, PatchFile, Session } from '@/api/loomTypes'
import { agentSessionQueryKey } from './agentSession'
import {
  agentDiffQueryKey, diffReadDue, diffSignal, fileNote, fileSubline, hunkHeaderParts, initialOpenFiles,
  lineKind, patchScope, patchTotals, shortBase, splitPath, statusKey,
} from './agentChanges'

const file = (over: Partial<PatchFile> = {}): PatchFile => ({
  path: 'api/internal/x.go', old_path: '', status: 'M', binary: false, added: 2, removed: 1,
  hunks: [{ header: '@@ -1,2 +1,3 @@ func X', lines: [' a', '+b', '-c'], cut: null }], omitted: '', ...over,
})

const loom = (over: Partial<Session> = {}): Session => ({
  id: 7, title: 't', branch: 'b', group: 'working', status: 'Ready', since: '',
  wait: { reason: '', detail: '' }, last_message: '', remote_url: '', asks: null, jobs: null, ...over,
})

describe('agentDiffQueryKey', () => {
  it('is rooted at agent-diff', () => expect(agentDiffQueryKey('ADEVT', 685)).toEqual(['agent-diff', 'ADEVT', 685]))

  it('stays outside projects and the session view key', () => {
    const key = agentDiffQueryKey('ADEVT', 685)
    expect(key[0]).not.toBe('projects')
    const session = agentSessionQueryKey('ADEVT', 685)
    expect(key.slice(0, session.length)).not.toEqual(session)
  })

  it('takes a namespace', () => {
    expect(agentDiffQueryKey('ADEVT', 685, 'acme')).toEqual(['namespaces', 'acme', 'agent-diff', 'ADEVT', 685])
  })
})

describe('splitPath', () => {
  it('splits a nested path', () => expect(splitPath('api/internal/x.go')).toEqual({ name: 'x.go', dir: 'api/internal/' }))
  it('gives a root file ./', () => expect(splitPath('Makefile')).toEqual({ name: 'Makefile', dir: './' }))
})

describe('fileSubline', () => {
  it('shows the old path of a rename or copy', () => {
    expect(fileSubline(file({ status: 'R', old_path: 'a/old.go' }))).toEqual({ kind: 'from', path: 'a/old.go' })
    expect(fileSubline(file({ status: 'C', old_path: 'a/old.go' }))).toEqual({ kind: 'from', path: 'a/old.go' })
  })

  it('falls back to the directory without an old path', () => {
    expect(fileSubline(file({ status: 'R', old_path: '' }))).toEqual({ kind: 'dir', dir: 'api/internal/' })
  })

  it('ignores a stray old path on a modification', () => {
    expect(fileSubline(file({ status: 'M', old_path: 'a/old.go' })).kind).toBe('dir')
  })
})

describe('fileNote', () => {
  it('is null for a file with hunks', () => expect(fileNote(file())).toBeNull())

  it('counts the lines of an omitted file', () => {
    expect(fileNote(file({ omitted: 'lines', added: 5000, removed: 104, hunks: null }))).toEqual({ kind: 'lines', lines: 5104 })
  })

  it('reads the budget, which wins over binary', () => {
    expect(fileNote(file({ omitted: 'budget', hunks: null }))).toEqual({ kind: 'budget' })
    expect(fileNote(file({ omitted: 'budget', binary: true, hunks: null }))).toEqual({ kind: 'budget' })
  })

  it('passes an unknown reason through', () => {
    expect(fileNote(file({ omitted: 'size', hunks: null }))).toEqual({ kind: 'other', reason: 'size' })
  })

  it('reads a binary file', () => {
    expect(fileNote(file({ binary: true, hunks: null, added: 0, removed: 0 }))).toEqual({ kind: 'binary' })
  })

  it('reads a file with no hunks, null or empty, as empty', () => {
    expect(fileNote(file({ hunks: null }))).toEqual({ kind: 'empty' })
    expect(fileNote(file({ hunks: [] }))).toEqual({ kind: 'empty' })
  })
})

describe('patchTotals', () => {
  it('is zero for null files', () => expect(patchTotals(null)).toEqual({ files: 0, added: 0, removed: 0 }))

  it('sums the files', () => {
    expect(patchTotals([file(), file({ added: 5, removed: 0 })])).toEqual({ files: 2, added: 7, removed: 1 })
  })
})

describe('lineKind', () => {
  it('reads the first character', () => {
    expect(lineKind('+x')).toBe('add')
    expect(lineKind('-x')).toBe('del')
    expect(lineKind('\\ No newline at end of file')).toBe('meta')
    expect(lineKind(' x')).toBe('context')
    expect(lineKind('')).toBe('context')
  })
})

describe('hunkHeaderParts', () => {
  it('splits the range from the section heading', () => {
    expect(hunkHeaderParts('@@ -401,6 +401,19 @@ func Turns')).toEqual({ range: '@@ -401,6 +401,19 @@', rest: ' func Turns' })
  })

  it('is null for text that is not a hunk header', () => expect(hunkHeaderParts('garbage')).toBeNull())
})

describe('statusKey', () => {
  it('names the known letters', () => {
    expect(statusKey('A')).toBe('agentChanges.status.added')
    expect(statusKey('M')).toBe('agentChanges.status.modified')
    expect(statusKey('D')).toBe('agentChanges.status.deleted')
    expect(statusKey('R')).toBe('agentChanges.status.renamed')
    expect(statusKey('C')).toBe('agentChanges.status.copied')
  })

  it('has no key for a letter this build does not know', () => expect(statusKey('T')).toBeNull())
})

describe('shortBase', () => {
  it('keeps seven characters', () => {
    expect(shortBase('0123456789abcdef')).toBe('0123456')
    expect(shortBase('')).toBe('')
  })
})

describe('initialOpenFiles', () => {
  const patch = (files: PatchFile[] | null): Patch => ({ base: 'b', files })

  it('opens a lone file', () => expect(initialOpenFiles(patch([file()]))).toEqual(new Set(['api/internal/x.go'])))

  it('opens nothing for several files or none', () => {
    expect(initialOpenFiles(patch([file(), file({ path: 'b.go' })]))).toEqual(new Set())
    expect(initialOpenFiles(patch(null))).toEqual(new Set())
  })
})

describe('diffSignal', () => {
  it('reads zero counts and no head from a session with neither', () => {
    expect(diffSignal(loom())).toEqual({ status: 'Ready', added: 0, removed: 0, head: '' })
  })

  it('reads the counts and the head', () => {
    expect(diffSignal(loom({ diff: { added: 4, removed: 2 }, head: 'h1' }))).toEqual({ status: 'Ready', added: 4, removed: 2, head: 'h1' })
  })
})

describe('diffReadDue', () => {
  const sig = (status: string, added = 0, removed = 0, head = 'h1') => ({ status, added, removed, head })

  it('is false without a previous signal', () => expect(diffReadDue(null, sig('Ready', 3, 1))).toBe(false))

  it('is true when a count changes', () => {
    expect(diffReadDue(sig('Ready', 1, 0), sig('Ready', 2, 0))).toBe(true)
    expect(diffReadDue(sig('Ready', 1, 0), sig('Ready', 1, 1))).toBe(true)
  })

  it('is true when the head moves with the counts unchanged (a commit empties the uncommitted view)', () => {
    expect(diffReadDue(sig('Running', 1, 1, 'h1'), sig('Running', 1, 1, 'h2'))).toBe(true)
  })

  it('is true when a running session stops', () => {
    expect(diffReadDue(sig('Running'), sig('Ready'))).toBe(true)
    expect(diffReadDue(sig('Running'), sig('Paused'))).toBe(true)
  })

  it('is false when a session starts running', () => expect(diffReadDue(sig('Ready'), sig('Running'))).toBe(false))

  it('is false for an identical signal', () => {
    expect(diffReadDue(sig('Running', 1, 1), sig('Running', 1, 1))).toBe(false)
    expect(diffReadDue(sig('Ready', 1, 1), sig('Ready', 1, 1))).toBe(false)
  })
})

describe('patchScope', () => {
  const A = 'a'.repeat(40)

  it('is the uncommitted view on the short head for an answer against the head', () => {
    expect(patchScope({ base: 'b'.repeat(40), head: A, against: 'head', files: [] })).toEqual({ kind: 'uncommitted', head: 'aaaaaaa' })
  })

  it('names no head when loom sent none', () => {
    expect(patchScope({ base: 'b'.repeat(40), head: '', against: 'head', files: [] })).toEqual({ kind: 'uncommitted', head: '' })
    expect(patchScope({ base: 'b'.repeat(40), against: 'head', files: [] })).toEqual({ kind: 'uncommitted', head: '' })
  })

  it("is the full diff on the short base for an older loom's answer, or one against the base", () => {
    expect(patchScope({ base: 'b'.repeat(40), head: A, files: [] })).toEqual({ kind: 'base', base: 'bbbbbbb' })
    expect(patchScope({ base: 'b'.repeat(40), head: A, against: 'base', files: [] })).toEqual({ kind: 'base', base: 'bbbbbbb' })
  })
})
