import { describe, expect, it } from 'vitest'
import { DEFAULT_SORT, shownSort, sortOptionKeys } from './workItemSort'

describe('sortOptionKeys', () => {
  it('lists the sorts without complexity unless the page filters by it', () => {
    expect(sortOptionKeys(false)).not.toContain('complexity')
    expect(sortOptionKeys(true)).toContain('complexity')
  })
  it('puts complexity after priority', () => {
    const keys = sortOptionKeys(true)
    expect(keys.indexOf('complexity')).toBe(keys.indexOf('priority') + 1)
  })
  it('offers the default sort', () => {
    expect(sortOptionKeys(false)).toContain(DEFAULT_SORT.sort)
  })
})

describe('shownSort', () => {
  const offered = sortOptionKeys(false)
  it('keeps a sort the page offers, with its order', () => {
    expect(shownSort('priority', 'asc', offered)).toEqual({ sort: 'priority', order: 'asc' })
  })
  it('falls back to the default sort and order when the stored sort is not offered', () => {
    expect(shownSort('complexity', 'asc', offered)).toEqual(DEFAULT_SORT)
    expect(shownSort('complexity', 'desc', offered)).toEqual(DEFAULT_SORT)
  })
  it('keeps complexity where the page offers it', () => {
    expect(shownSort('complexity', 'asc', sortOptionKeys(true))).toEqual({ sort: 'complexity', order: 'asc' })
  })
  it('falls back for an unknown key', () => {
    expect(shownSort('nonsense', 'asc', offered)).toEqual(DEFAULT_SORT)
  })
})
