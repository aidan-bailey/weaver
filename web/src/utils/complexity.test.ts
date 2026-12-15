import { describe, expect, it } from 'vitest'
import { COMPLEXITIES, isComplexity, parseComplexityFilter } from './complexity'

describe('COMPLEXITIES', () => {
  it('lists the levels from easiest to hardest', () => {
    expect([...COMPLEXITIES]).toEqual(['low', 'medium', 'high', 'xhigh'])
  })
})

describe('isComplexity', () => {
  it('accepts a level', () => {
    expect(isComplexity('xhigh')).toBe(true)
  })

  it('rejects an old number, a number string, nothing and an unknown name', () => {
    expect(isComplexity('3')).toBe(false)
    expect(isComplexity(3)).toBe(false)
    expect(isComplexity(null)).toBe(false)
    expect(isComplexity(undefined)).toBe(false)
    expect(isComplexity('none')).toBe(false)
    expect(isComplexity('bogus')).toBe(false)
  })
})

describe('parseComplexityFilter', () => {
  it('keeps levels and none, first occurrence only, in input order', () => {
    expect(parseComplexityFilter(['low', 'bogus', 'none', 'low'])).toEqual(['low', 'none'])
    expect(parseComplexityFilter(['xhigh', 'low'])).toEqual(['xhigh', 'low'])
  })

  it('returns undefined when nothing survives', () => {
    expect(parseComplexityFilter(['bogus'])).toBeUndefined()
    expect(parseComplexityFilter(['3'])).toBeUndefined()
    expect(parseComplexityFilter([])).toBeUndefined()
    expect(parseComplexityFilter(undefined)).toBeUndefined()
    expect(parseComplexityFilter(null)).toBeUndefined()
  })
})
