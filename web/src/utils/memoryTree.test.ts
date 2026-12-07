import { describe, it, expect } from 'vitest'
import { buildMemoryTree } from './memoryTree'
import type { MemoryDeletedFile, MemoryFile } from './memoryTypes'

function file(path: string): MemoryFile {
  return {
    path,
    version: 1,
    version_id: `v-${path}`,
    content: '',
    content_hash: null,
    author: 'claude',
    updated_at: '2026-01-01T00:00:00Z',
    invalid_facts: 0,
  }
}

function gone(path: string): MemoryDeletedFile {
  return { path, version: 2, version_id: `d-${path}`, author: 'human', deleted_at: '2026-01-02T00:00:00Z' }
}

describe('buildMemoryTree', () => {
  it('nests files under a directory row, sorted by name', () => {
    const rows = buildMemoryTree([file('b.md'), file('a/x.md'), file('a/y.md')])
    expect(rows.map((r) => [r.kind, r.path, r.depth])).toEqual([
      ['dir', 'a', 0],
      ['file', 'a/x.md', 1],
      ['file', 'a/y.md', 1],
      ['file', 'b.md', 0],
    ])
  })

  it('merges a deleted file in place', () => {
    const rows = buildMemoryTree([file('b.md'), file('a/x.md'), file('a/y.md')], [gone('a/z.md')])
    expect(rows.map((r) => r.path)).toEqual(['a', 'a/x.md', 'a/y.md', 'a/z.md', 'b.md'])
    const z = rows[3]
    expect(z.kind === 'file' && z.deleted).toBe(true)
    expect(z.kind === 'file' && z.deletedFile?.version_id).toBe('d-a/z.md')
    const x = rows[1]
    expect(x.kind === 'file' && x.deleted).toBe(false)
    expect(x.kind === 'file' && x.file?.path).toBe('a/x.md')
  })

  it('returns no rows for no files', () => {
    expect(buildMemoryTree([])).toEqual([])
    expect(buildMemoryTree([], [])).toEqual([])
  })

  it('interleaves directories and files by name', () => {
    const rows = buildMemoryTree([file('c.md'), file('b/q.md'), file('a.md')])
    expect(rows.map((r) => r.path)).toEqual(['a.md', 'b', 'b/q.md', 'c.md'])
  })

  it('emits each directory once and nests deeper levels', () => {
    const rows = buildMemoryTree([file('a/b/c.md'), file('a/b/d.md'), file('a/e.md')])
    expect(rows.map((r) => [r.kind, r.path, r.name, r.depth])).toEqual([
      ['dir', 'a', 'a', 0],
      ['dir', 'a/b', 'b', 1],
      ['file', 'a/b/c.md', 'c.md', 2],
      ['file', 'a/b/d.md', 'd.md', 2],
      ['file', 'a/e.md', 'e.md', 1],
    ])
  })

  it('shows a path that is both live and deleted once, as live', () => {
    const rows = buildMemoryTree([file('a.md')], [gone('a.md')])
    expect(rows).toHaveLength(1)
    const r = rows[0]
    expect(r.kind === 'file' && r.deleted).toBe(false)
  })
})
