import { describe, it, expect } from 'vitest'
import {
  MEMORY_MAX_CONTENT_BYTES,
  isLivePath,
  isMemoryTooLarge,
  memoryPathConflict,
  memoryPathProblem,
  utf8ByteLength,
  validateMemoryPath,
} from './memoryPath'

describe('validateMemoryPath', () => {
  // Rows port TestValidateMemoryPath and TestValidateMemoryPath_LongestAllowed
  // in api/internal/service/memory_rules_test.go.
  const rows: [string, ReturnType<typeof validateMemoryPath>][] = [
    ['a.md', null],
    ['feedback_tests.md', null],
    ['sub/dir/x.md', null],
    ['a/b/c/d.md', null],
    ['d1/d2/d3/f.md', null],
    ['sub/MEMORY.md', null],
    ['1.md', null],
    ['_x.md', null],
    ['a-b.c.md', null],
    ['x'.repeat(252) + '.md', null],
    ['MEMORY.md', 'memory_index_not_storable'],
    ['memory.md', 'memory_index_not_storable'],
    ['Memory.MD', 'memory_index_not_storable'],
    ['memory.MD', 'memory_index_not_storable'],
    ['', 'memory_path_invalid'],
    ['/a.md', 'memory_path_invalid'],
    ['a\\b.md', 'memory_path_invalid'],
    ['./a.md', 'memory_path_invalid'],
    ['../a.md', 'memory_path_invalid'],
    ['a//b.md', 'memory_path_invalid'],
    ['a.md/', 'memory_path_invalid'],
    ['.hidden.md', 'memory_path_invalid'],
    ['a.txt', 'memory_path_invalid'],
    ['A.MD', 'memory_path_invalid'],
    ['café.md', 'memory_path_invalid'],
    ['a/b/c/d/e.md', 'memory_path_invalid'],
    ['d1/d2/d3/d4/f.md', 'memory_path_invalid'],
    ['a'.repeat(253) + '.md', 'memory_path_invalid'],
    ['x'.repeat(253) + '.md', 'memory_path_invalid'],
    ['.md', 'memory_path_invalid'],
    ['a b.md', 'memory_path_invalid'],
    ['sub/.md', 'memory_path_invalid'],
  ]
  it.each(rows)('%j -> %s', (p, want) => {
    expect(validateMemoryPath(p)).toBe(want)
  })

  it('counts a path in bytes, not characters', () => {
    // 'é' is two bytes but already refused by the segment rule; the byte cap is
    // checked first for a long ASCII path and the 255-byte boundary is exact.
    expect(utf8ByteLength('x'.repeat(252) + '.md')).toBe(255)
    expect(utf8ByteLength('x'.repeat(253) + '.md')).toBe(256)
  })
})

describe('memoryPathConflict', () => {
  it('flags a parent that is a live file', () => {
    expect(memoryPathConflict('a.md/b.md', ['a.md'])).toBe('parent_is_file')
  })
  it('flags a path that is a directory of live files', () => {
    expect(memoryPathConflict('a.md', ['a.md/b.md'])).toBe('is_directory')
  })
  it('does not confuse sibling names', () => {
    expect(memoryPathConflict('a/b.md', ['a.md'])).toBeNull()
    expect(memoryPathConflict('ab.md', ['a.md/x.md'])).toBeNull()
  })
  it('flags a deeper ancestor that is a live file', () => {
    expect(memoryPathConflict('a/b.md/c.md', ['a/b.md'])).toBe('parent_is_file')
  })
  it('allows a new path with no live neighbours', () => {
    expect(memoryPathConflict('new.md', ['a.md', 'dir/x.md'])).toBeNull()
  })
})

describe('isLivePath', () => {
  it('is false for a path with no live version', () => {
    expect(isLivePath('old.md', [])).toBe(false)
  })
  it('is true for a listed path', () => {
    expect(isLivePath('a.md', ['a.md', 'b.md'])).toBe(true)
  })
})

describe('isMemoryTooLarge', () => {
  it('allows exactly the limit and refuses a byte more', () => {
    expect(isMemoryTooLarge('a'.repeat(MEMORY_MAX_CONTENT_BYTES))).toBe(false)
    expect(isMemoryTooLarge('a'.repeat(MEMORY_MAX_CONTENT_BYTES + 1))).toBe(true)
  })
  it('counts bytes, not characters', () => {
    expect(isMemoryTooLarge('é'.repeat(MEMORY_MAX_CONTENT_BYTES / 2 + 1))).toBe(true)
  })
})

describe('utf8ByteLength', () => {
  it('counts UTF-8 bytes', () => {
    expect(utf8ByteLength('é')).toBe(2)
    expect(utf8ByteLength('日本')).toBe(6)
    expect(utf8ByteLength('😀')).toBe(4)
  })
  it('matches the content limit for 256 KiB of ASCII', () => {
    expect(utf8ByteLength('a'.repeat(262144))).toBe(MEMORY_MAX_CONTENT_BYTES)
  })
})

describe('memoryPathProblem', () => {
  const live = ['a.md', 'dir/b.md']
  it('is null for a free, valid path', () => {
    expect(memoryPathProblem('c.md', live)).toBeNull()
    expect(memoryPathProblem('dir/c.md', live)).toBeNull()
  })
  it('reports the server rule first, even for a live path', () => {
    expect(memoryPathProblem('MEMORY.md', ['MEMORY.md'])).toEqual({ kind: 'invalid', key: 'memory_index_not_storable' })
    expect(memoryPathProblem('no-suffix', live)).toEqual({ kind: 'invalid', key: 'memory_path_invalid' })
    expect(memoryPathProblem('', live)).toEqual({ kind: 'invalid', key: 'memory_path_invalid' })
  })
  it('reports a live file before a name clash', () => {
    expect(memoryPathProblem('a.md', live)).toEqual({ kind: 'exists' })
    expect(memoryPathProblem('a.md', ['a.md', 'a.md/b.md'])).toEqual({ kind: 'exists' })
  })
  it('reports a name clash with a live file or directory', () => {
    expect(memoryPathProblem('a.md/c.md', live)).toEqual({ kind: 'conflict', reason: 'parent_is_file' })
    expect(memoryPathProblem('dir', ['dir/b.md'])).toEqual({ kind: 'invalid', key: 'memory_path_invalid' })
    expect(memoryPathProblem('x.md', ['x.md/y.md'])).toEqual({ kind: 'conflict', reason: 'is_directory' })
  })
  it('allows a path that only has a deleted file', () => {
    expect(memoryPathProblem('gone.md', live)).toBeNull()
  })
})
