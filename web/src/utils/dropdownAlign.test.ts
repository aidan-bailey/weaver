import { describe, it, expect } from 'vitest'
import { shouldAlignDropdownRight } from './dropdownAlign'

describe('shouldAlignDropdownRight', () => {
  it('returns false when menu fits inside viewport from trigger left edge', () => {
    expect(shouldAlignDropdownRight(200, 120, 180, 1024)).toBe(false)
  })

  it('returns false when menu aligns flush with viewport right edge', () => {
    expect(shouldAlignDropdownRight(844, 120, 180, 1024)).toBe(false)
  })

  it('returns true when default 180px menu would overflow viewport right edge', () => {
    expect(shouldAlignDropdownRight(880, 120, 180, 1024)).toBe(true)
  })

  it('respects custom minMenuWidth (e.g. 340px InboxPage dropdown)', () => {
    // At left=750 on 1024px viewport, a 180px menu fits (930 <= 1024),
    // but a 340px menu overflows (1090 > 1024).
    expect(shouldAlignDropdownRight(750, 200, 180, 1024)).toBe(false)
    expect(shouldAlignDropdownRight(750, 200, 340, 1024)).toBe(true)
  })

  it('respects wide SavedSearchSelector 22rem (~387px at 17.6px root) menu in RTL or right-side positions', () => {
    expect(shouldAlignDropdownRight(700, 140, 22 * 17.6, 1024)).toBe(true)
    expect(shouldAlignDropdownRight(100, 140, 22 * 17.6, 1024)).toBe(false)
  })

  it('uses triggerWidth when wider than minMenuWidth', () => {
    expect(shouldAlignDropdownRight(800, 260, 180, 1024)).toBe(true)
  })
})
