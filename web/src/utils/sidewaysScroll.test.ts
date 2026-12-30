import { describe, expect, it } from 'vitest'
import { columnScrollLeft, hiddenEnds } from './sidewaysScroll'

describe('hiddenEnds', () => {
  const box = (scrollLeft: number) => ({ scrollLeft, clientWidth: 400, scrollWidth: 1000 })

  it('at the start hides only what comes after, in both directions', () => {
    expect(hiddenEnds(box(0))).toEqual({ before: false, after: true })
  })

  it('in the middle hides something at both ends', () => {
    expect(hiddenEnds(box(300))).toEqual({ before: true, after: true })
    expect(hiddenEnds(box(-300))).toEqual({ before: true, after: true })
  })

  it('at the end hides only what comes before, a fraction of a pixel short too', () => {
    expect(hiddenEnds(box(600))).toEqual({ before: true, after: false })
    expect(hiddenEnds(box(-600))).toEqual({ before: true, after: false })
    expect(hiddenEnds(box(-599.5))).toEqual({ before: true, after: false })
  })

  it('hides nothing when everything fits', () => {
    expect(hiddenEnds({ scrollLeft: 0, clientWidth: 400, scrollWidth: 400 })).toEqual({ before: false, after: false })
  })
})

describe('columnScrollLeft', () => {
  it('goes to the start of the next column', () => {
    expect(columnScrollLeft(0, 1, 304, false)).toBe(304)
    expect(columnScrollLeft(100, 1, 304, false)).toBe(304)
    expect(columnScrollLeft(304, 1, 304, false)).toBe(608)
  })

  it('goes back to the start of the previous column, and no further than the first', () => {
    expect(columnScrollLeft(608, -1, 304, false)).toBe(304)
    expect(columnScrollLeft(400, -1, 304, false)).toBe(304)
    expect(columnScrollLeft(100, -1, 304, false)).toBe(0)
    expect(columnScrollLeft(0, -1, 304, false)).toBe(0)
  })

  it('counts a scroll that ended a fraction short as on the column', () => {
    expect(columnScrollLeft(303.6, 1, 304, false)).toBe(608)
    expect(columnScrollLeft(304.4, -1, 304, false)).toBe(0)
  })

  it('mirrors on a right-to-left page', () => {
    expect(columnScrollLeft(0, 1, 304, true)).toBe(-304)
    expect(columnScrollLeft(-304, 1, 304, true)).toBe(-608)
    expect(columnScrollLeft(-608, -1, 304, true)).toBe(-304)
    expect(Object.is(columnScrollLeft(-304, -1, 304, true), 0)).toBe(true)
  })
})
