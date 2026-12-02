import { describe, expect, it } from 'vitest'
import { ASSISTANT_DEFAULT_WIDTH, ASSISTANT_MIN_WIDTH, clampAssistantWidth, dragAssistantWidth } from './assistantWidth'

describe('clampAssistantWidth', () => {
  it('keeps a width between the minimum and 60% of the viewport', () => {
    expect(clampAssistantWidth(500, 1600)).toBe(500)
    expect(clampAssistantWidth(100, 1600)).toBe(ASSISTANT_MIN_WIDTH)
    expect(clampAssistantWidth(1400, 1600)).toBe(960)
  })

  it('always allows the default width, even on a narrow screen', () => {
    expect(clampAssistantWidth(ASSISTANT_DEFAULT_WIDTH, 640)).toBe(ASSISTANT_DEFAULT_WIDTH)
    expect(clampAssistantWidth(600, 640)).toBe(ASSISTANT_DEFAULT_WIDTH)
  })

  it('falls back to the default for a stored value that is not a usable number', () => {
    expect(clampAssistantWidth(undefined, 1600)).toBe(ASSISTANT_DEFAULT_WIDTH)
    expect(clampAssistantWidth('wide', 1600)).toBe(ASSISTANT_DEFAULT_WIDTH)
    expect(clampAssistantWidth(Number.NaN, 1600)).toBe(ASSISTANT_DEFAULT_WIDTH)
    expect(clampAssistantWidth(512.6, 1600)).toBe(513)
  })
})

describe('dragAssistantWidth', () => {
  it('widens the panel as its left edge moves left, and narrows it as it moves right', () => {
    expect(dragAssistantWidth(420, 1000, 900, 1600)).toBe(520)
    expect(dragAssistantWidth(520, 900, 950, 1600)).toBe(470)
  })

  it('stops at the bounds', () => {
    expect(dragAssistantWidth(420, 1000, 0, 1600)).toBe(960)
    expect(dragAssistantWidth(420, 1000, 1500, 1600)).toBe(ASSISTANT_MIN_WIDTH)
  })
})
