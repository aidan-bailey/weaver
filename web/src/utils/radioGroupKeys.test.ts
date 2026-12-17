import { describe, expect, it } from 'vitest'
import { radioKeyTarget, tabbableRadioIndex } from './radioGroupKeys'

describe('tabbableRadioIndex', () => {
  it('is the checked radio', () => {
    expect(tabbableRadioIndex(5, 3)).toBe(3)
  })
  it('is the first radio when none is checked, or the checked index is out of range', () => {
    expect(tabbableRadioIndex(5, -1)).toBe(0)
    expect(tabbableRadioIndex(5, 5)).toBe(0)
  })
})

describe('radioKeyTarget', () => {
  it('moves forward on Right and Down, wrapping at the end', () => {
    expect(radioKeyTarget('ArrowRight', 1, 4)).toBe(2)
    expect(radioKeyTarget('ArrowDown', 1, 4)).toBe(2)
    expect(radioKeyTarget('ArrowRight', 3, 4)).toBe(0)
    expect(radioKeyTarget('ArrowDown', 3, 4)).toBe(0)
  })
  it('moves back on Left and Up, wrapping at the start', () => {
    expect(radioKeyTarget('ArrowLeft', 2, 4)).toBe(1)
    expect(radioKeyTarget('ArrowUp', 2, 4)).toBe(1)
    expect(radioKeyTarget('ArrowLeft', 0, 4)).toBe(3)
    expect(radioKeyTarget('ArrowUp', 0, 4)).toBe(3)
  })
  it('goes to the ends on Home and End', () => {
    expect(radioKeyTarget('Home', 2, 4)).toBe(0)
    expect(radioKeyTarget('End', 1, 4)).toBe(3)
  })
  it('stays on the only radio', () => {
    expect(radioKeyTarget('ArrowRight', 0, 1)).toBe(0)
    expect(radioKeyTarget('ArrowLeft', 0, 1)).toBe(0)
  })
  it('ignores other keys and an empty group', () => {
    expect(radioKeyTarget('Tab', 1, 4)).toBeNull()
    expect(radioKeyTarget('a', 1, 4)).toBeNull()
    expect(radioKeyTarget('ArrowRight', 0, 0)).toBeNull()
  })
})
