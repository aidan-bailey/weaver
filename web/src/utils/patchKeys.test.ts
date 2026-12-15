import { describe, it, expect } from 'vitest'
import type { PatchFile } from '@/api/loomTypes'
import { initialOpenKeys, patchFileKeys } from './patchKeys'

const file = (path: string, status = 'M'): PatchFile => ({
  path, old_path: '', status, binary: false, added: 1, removed: 1, hunks: null, omitted: '',
})

describe('patchFileKeys', () => {
  it('gives two files with one path distinct keys', () => {
    const keys = patchFileKeys([file('link', 'D'), file('link', 'A')])
    expect(keys).toHaveLength(2)
    expect(keys[0]).not.toBe(keys[1])
  })

  it('keeps the keys of distinct paths stable when a later file is added', () => {
    const before = patchFileKeys([file('a.go'), file('b.go')])
    const after = patchFileKeys([file('a.go'), file('b.go'), file('c.go')])
    expect(after.slice(0, 2)).toEqual(before)
    expect(new Set(after).size).toBe(3)
  })

  it('is empty for no files', () => expect(patchFileKeys([])).toEqual([]))
})

describe('initialOpenKeys', () => {
  it('opens a lone file', () => {
    const files = [file('a.go')]
    expect(initialOpenKeys(files)).toEqual(new Set(patchFileKeys(files)))
  })

  it('opens nothing for two files or none', () => {
    expect(initialOpenKeys([file('a.go'), file('b.go')])).toEqual(new Set())
    expect(initialOpenKeys([])).toEqual(new Set())
  })
})
