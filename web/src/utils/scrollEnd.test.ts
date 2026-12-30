import { describe, expect, it } from 'vitest'
import { measure, shrankFromEnd } from './scrollEnd'

const pane = (scrollTop: number, clientHeight: number, scrollHeight = 1000) => ({ scrollTop, clientHeight, scrollHeight })

describe('measure', () => {
  it('takes a reader near the end for one at the end', () => {
    expect(measure(pane(600, 400))).toEqual({ atBottom: true, fromBottom: 400, top: 600, height: 400 })
    expect(measure(pane(552, 400)).atBottom).toBe(true)
    expect(measure(pane(551, 400)).atBottom).toBe(false)
  })
})

describe('shrankFromEnd', () => {
  const atEnd = measure(pane(600, 400))

  it('is a pane that something below made smaller under a reader at its end', () => {
    expect(shrankFromEnd(atEnd, pane(600, 300))).toBe(true)
    expect(shrankFromEnd(atEnd, pane(600, 400))).toBe(false)
  })

  it('is no reader who scrolled up', () => {
    expect(shrankFromEnd(measure(pane(100, 400)), pane(100, 300))).toBe(false)
  })

  it('is no fold that opened: the content grew, not the pane', () => {
    expect(shrankFromEnd(atEnd, pane(600, 400, 1500))).toBe(false)
  })

  it('is no pane that is hidden', () => {
    expect(shrankFromEnd(atEnd, pane(0, 0, 0))).toBe(false)
  })
})
