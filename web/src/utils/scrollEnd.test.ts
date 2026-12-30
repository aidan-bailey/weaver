import { describe, expect, it } from 'vitest'
import { measure, place, shrankFromEnd } from './scrollEnd'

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

describe('place', () => {
  const up = measure(pane(100, 400))
  const atEnd = measure(pane(600, 400))
  const hidden = () => pane(0, 0, 0)

  it('scrolls to the end, to where an earlier page left the reader, or not at all, and measures', () => {
    const end = pane(600, 400, 1500)
    // The browser stops at the last offset there is; a plain object keeps what it is given.
    expect(place(end, atEnd, 'end')).toMatchObject({ atBottom: true, top: 1500 })
    const earlier = pane(100, 400, 1800)
    expect(place(earlier, up, 'fromBottom')).toMatchObject({ top: 900, fromBottom: 900 })
    const here = pane(100, 400, 1500)
    expect(place(here, up, 'here')).toEqual(measure(here))
    expect(here.scrollTop).toBe(100)
  })

  it('neither measures nor scrolls a pane that is hidden', () => {
    for (const to of ['here', 'fromBottom'] as const) {
      const el = hidden()
      expect(place(el, up, to)).toBe(up)
      expect(place(el, atEnd, to)).toBe(atEnd)
      expect(el.scrollTop).toBe(0)
    }
  })

  it('keeps a reader at the end through what comes while the pane is hidden', () => {
    const el = hidden()
    let last = place(el, atEnd, 'end')
    last = place(el, last, 'here')
    expect(last.atBottom).toBe(true)
    expect(el.scrollTop).toBe(0)
    const shown = pane(600, 400, 1500)
    expect(place(shown, last, 'end')).toMatchObject({ atBottom: true, top: 1500 })
  })

  it('takes a reader who had scrolled up to the end of a hidden pane once they sent a message', () => {
    expect(place(hidden(), up, 'end').atBottom).toBe(true)
  })
})
