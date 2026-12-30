import { describe, expect, it, vi } from 'vitest'
import { NO_EXTRAS } from './agentMessage'
import { begin, NO_SENDS, type SendsState } from './agentSends'
import { clearSends, getSends, subscribeSends, updateSends } from './agentSendStore'

const add = (state: SendsState) =>
  begin(state, { ...NO_EXTRAS, key: 'k', text: 'hello', mode: 'when_finished', knownIds: [], sinceTurn: -1 })

// The store is one per module, so each test takes its own session keys.
describe('agentSendStore', () => {
  it('holds nothing for a session it has not seen', () => {
    expect(getSends('unknown')).toBe(NO_SENDS)
  })

  it('tells a subscriber once of an update, and then answers the new state', () => {
    const listener = vi.fn()
    subscribeSends('one', listener)
    updateSends('one', add)
    expect(listener).toHaveBeenCalledTimes(1)
    const state = getSends('one')
    expect(state.sends).toHaveLength(1)
    expect(getSends('one')).toBe(state)
  })

  it('tells nobody of an update that changes nothing', () => {
    const listener = vi.fn()
    subscribeSends('same', listener)
    updateSends('same', (s) => s)
    expect(listener).not.toHaveBeenCalled()
  })

  it('keeps sessions apart', () => {
    const other = vi.fn()
    subscribeSends('b', other)
    updateSends('a', add)
    expect(getSends('b')).toBe(NO_SENDS)
    expect(other).not.toHaveBeenCalled()
  })

  it('no longer calls a listener that left, and still calls the others', () => {
    const gone = vi.fn()
    const stays = vi.fn()
    const unsubscribe = subscribeSends('left', gone)
    subscribeSends('left', stays)
    unsubscribe()
    updateSends('left', add)
    expect(gone).not.toHaveBeenCalled()
    expect(stays).toHaveBeenCalledTimes(1)
  })
})

describe('clearSends', () => {
  it("forgets every session's sends and tells their subscribers", () => {
    updateSends('first', add)
    updateSends('second', add)
    const listener = vi.fn()
    subscribeSends('first', listener)
    clearSends()
    expect(getSends('first')).toBe(NO_SENDS)
    expect(getSends('second')).toBe(NO_SENDS)
    expect(listener).toHaveBeenCalledTimes(1)
    updateSends('first', add)
    expect(listener).toHaveBeenCalledTimes(2)
  })
})
