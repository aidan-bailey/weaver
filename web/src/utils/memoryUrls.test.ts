import { describe, expect, it } from 'vitest'
import { memoriesPath } from './memoryUrls'

const base = '/p/x/repositories/r'

describe('memoriesPath', () => {
  it('encodes each path segment and keeps the slashes', () => {
    expect(memoriesPath(base, 'a b/c.md')).toBe('/p/x/repositories/r/memories/a%20b/c.md')
    expect(memoriesPath(base, 'dir/ü?#.md')).toBe('/p/x/repositories/r/memories/dir/%C3%BC%3F%23.md')
  })

  it('points at the memories root for an empty path', () => {
    expect(memoriesPath(base, '')).toBe(`${base}/memories`)
  })

  it('appends params and drops the empty ones', () => {
    expect(memoriesPath(base, '', { deleted: '1' })).toBe(`${base}/memories?deleted=1`)
    expect(memoriesPath(base, 'a.md', { tab: 'history', v: '' })).toBe(`${base}/memories/a.md?tab=history`)
    expect(memoriesPath(base, 'a.md', { v: '', compare: '' })).toBe(`${base}/memories/a.md`)
  })
})
