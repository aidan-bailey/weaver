import { beforeEach, describe, expect, it, vi } from 'vitest'
import { getChosenSendMode, resetChosenSendMode, setChosenSendMode, subscribeChosenSendMode } from './sendModeStore'

describe('the chosen send mode', () => {
  beforeEach(() => resetChosenSendMode())

  it('is null until one is chosen', () => {
    expect(getChosenSendMode()).toBeNull()
  })

  it('is what every reader sees, the last choice winning', () => {
    setChosenSendMode('now')
    setChosenSendMode('next_step')
    expect(getChosenSendMode()).toBe('next_step')
  })

  it('tells every subscriber of a choice, until it unsubscribes', () => {
    const first = vi.fn()
    const second = vi.fn()
    const stopFirst = subscribeChosenSendMode(first)
    const stopSecond = subscribeChosenSendMode(second)
    setChosenSendMode('now')
    expect(first).toHaveBeenCalledTimes(1)
    expect(second).toHaveBeenCalledTimes(1)
    stopFirst()
    setChosenSendMode('when_finished')
    expect(first).toHaveBeenCalledTimes(1)
    expect(second).toHaveBeenCalledTimes(2)
    stopSecond()
  })

  it('is forgotten on reset, which subscribers hear of', () => {
    setChosenSendMode('now')
    const listener = vi.fn()
    const stop = subscribeChosenSendMode(listener)
    resetChosenSendMode()
    expect(getChosenSendMode()).toBeNull()
    expect(listener).toHaveBeenCalledTimes(1)
    stop()
  })
})
