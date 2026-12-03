import { describe, it, expect, vi, afterEach } from 'vitest'
import type { MouseEvent } from 'react'
import { isPlainLeftClick, middleClickProps, openInNewWindow } from './middleClick'

function makeMouseEvent(overrides: {
  button: number
  target?: unknown
  currentTarget?: unknown
}) {
  const preventDefault = vi.fn()
  const stopPropagation = vi.fn()
  const event = {
    button: overrides.button,
    target: overrides.target ?? { closest: () => null },
    currentTarget: overrides.currentTarget ?? {},
    preventDefault,
    stopPropagation,
  } as unknown as MouseEvent
  return { event, preventDefault, stopPropagation }
}

describe('openInNewWindow', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('opens the url in _blank with noopener,noreferrer', () => {
    const open = vi.fn()
    vi.stubGlobal('window', { open })
    openInNewWindow('/default/projects/WEAV/items/42')
    expect(open).toHaveBeenCalledWith('/default/projects/WEAV/items/42', '_blank', 'noopener,noreferrer')
  })
})

describe('middleClickProps', () => {
  it('returns an empty object when no callback is provided', () => {
    expect(middleClickProps(undefined)).toEqual({})
  })

  it('prevents default on middle mousedown to suppress browser autoscroll', () => {
    const onMiddleClick = vi.fn()
    const props = middleClickProps(onMiddleClick)
    const { event, preventDefault } = makeMouseEvent({ button: 1 })

    props.onMouseDown?.(event)
    expect(preventDefault).toHaveBeenCalledTimes(1)
    expect(onMiddleClick).not.toHaveBeenCalled()
  })

  it('does not prevent default on left or right mousedown', () => {
    const props = middleClickProps(vi.fn())
    for (const button of [0, 2]) {
      const { event, preventDefault } = makeMouseEvent({ button })
      props.onMouseDown?.(event)
      expect(preventDefault).not.toHaveBeenCalled()
    }
  })

  it('invokes onMiddleClick on middle auxclick', () => {
    const onMiddleClick = vi.fn()
    const props = middleClickProps(onMiddleClick)
    const { event, preventDefault, stopPropagation } = makeMouseEvent({ button: 1 })

    props.onAuxClick?.(event)
    expect(preventDefault).toHaveBeenCalledTimes(1)
    expect(stopPropagation).toHaveBeenCalledTimes(1)
    expect(onMiddleClick).toHaveBeenCalledTimes(1)
  })

  it('ignores non-middle auxclick events', () => {
    const onMiddleClick = vi.fn()
    const props = middleClickProps(onMiddleClick)
    const { event, preventDefault } = makeMouseEvent({ button: 2 })

    props.onAuxClick?.(event)
    expect(preventDefault).not.toHaveBeenCalled()
    expect(onMiddleClick).not.toHaveBeenCalled()
  })

  it('ignores middle clicks on nested interactive elements', () => {
    const onMiddleClick = vi.fn()
    const props = middleClickProps(onMiddleClick)
    const row = {}
    const nestedButton = {}
    const { event, preventDefault } = makeMouseEvent({
      button: 1,
      currentTarget: row,
      target: { closest: () => nestedButton },
    })

    props.onMouseDown?.(event)
    props.onAuxClick?.(event)
    expect(preventDefault).not.toHaveBeenCalled()
    expect(onMiddleClick).not.toHaveBeenCalled()
  })

  it('allows middle clicks when the element itself is a button', () => {
    const onMiddleClick = vi.fn()
    const props = middleClickProps(onMiddleClick)
    const button = { closest: () => button }
    const { event, preventDefault } = makeMouseEvent({
      button: 1,
      currentTarget: button,
      target: button,
    })

    props.onMouseDown?.(event)
    props.onAuxClick?.(event)
    expect(preventDefault).toHaveBeenCalledTimes(2)
    expect(onMiddleClick).toHaveBeenCalledTimes(1)
  })
})

describe('isPlainLeftClick', () => {
  const click = (overrides: Partial<Record<'button' | 'metaKey' | 'ctrlKey' | 'shiftKey' | 'altKey', number | boolean>> = {}) =>
    ({ button: 0, metaKey: false, ctrlKey: false, shiftKey: false, altKey: false, ...overrides }) as unknown as MouseEvent

  it('accepts an unmodified left click', () => {
    expect(isPlainLeftClick(click())).toBe(true)
  })

  it('rejects a middle or right click', () => {
    expect(isPlainLeftClick(click({ button: 1 }))).toBe(false)
    expect(isPlainLeftClick(click({ button: 2 }))).toBe(false)
  })

  it('rejects a click with a modifier key', () => {
    for (const key of ['metaKey', 'ctrlKey', 'shiftKey', 'altKey'] as const) {
      expect(isPlainLeftClick(click({ [key]: true }))).toBe(false)
    }
  })
})
