import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createTransientNotice } from './transientNotice'

describe('createTransientNotice', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  function make() {
    const seen: string[] = []
    return { seen, notice: createTransientNotice('', 3000, (v) => seen.push(v)) }
  }

  it('shows the value and puts the empty one back after the delay', () => {
    const { seen, notice } = make()
    notice.show('saved')
    vi.advanceTimersByTime(2999)
    expect(seen).toEqual(['saved'])
    vi.advanceTimersByTime(1)
    expect(seen).toEqual(['saved', ''])
  })
  it('restarts the countdown on a new show', () => {
    const { seen, notice } = make()
    notice.show('saved')
    vi.advanceTimersByTime(2000)
    notice.show('saved')
    vi.advanceTimersByTime(2000)
    expect(seen).toEqual(['saved', 'saved'])
    vi.advanceTimersByTime(1000)
    expect(seen).toEqual(['saved', 'saved', ''])
  })
  it('resets at once and leaves no countdown behind', () => {
    const { seen, notice } = make()
    notice.show('saved')
    notice.reset()
    expect(seen).toEqual(['saved', ''])
    vi.advanceTimersByTime(10000)
    expect(seen).toEqual(['saved', ''])
    expect(vi.getTimerCount()).toBe(0)
  })
  it('stops the countdown when disposed, so nothing is set after unmount', () => {
    const { seen, notice } = make()
    notice.show('saved')
    notice.dispose()
    vi.advanceTimersByTime(10000)
    expect(seen).toEqual(['saved'])
    expect(vi.getTimerCount()).toBe(0)
  })
})
