import { describe, expect, it } from 'vitest'
import type { AssistantScreen } from '@/api/assistantTypes'
import { PANEL_START, closePanel, onScreensRead, openAt, openNewest, screenForTitle, step, toggleWiden } from '@/utils/screenPanel'

function screen(number: number, title = `Screen ${number}`): AssistantScreen {
  return { id: `id-${number}`, number, title, bytes: 10, created_at: '2026-12-15T00:00:00Z' }
}

const one = [screen(1)]
const two = [screen(1), screen(2)]
const three = [screen(1), screen(2), screen(3)]

describe('PANEL_START', () => {
  it('is closed, narrow, showing nothing, and has seen no read', () => {
    expect(PANEL_START).toEqual({ open: false, widened: false, shown: null, seen: -1 })
  })
})

describe('onScreensRead', () => {
  it('marks the first read as seen and opens nothing, closed or open', () => {
    expect(onScreensRead(PANEL_START, two)).toEqual({ open: false, widened: false, shown: null, seen: 2 })
    const open = openAt(PANEL_START, 'id-1')
    expect(onScreensRead(open, two)).toEqual({ open: true, widened: false, shown: 'id-1', seen: 2 })
  })

  it('opens at the newest screen when a later read has a higher number, from closed', () => {
    const seen = onScreensRead(PANEL_START, one)
    expect(onScreensRead(seen, two)).toEqual({ open: true, widened: false, shown: 'id-2', seen: 2 })
  })

  it('opens at the newest screen from open on another screen', () => {
    const s = openAt(onScreensRead(PANEL_START, two), 'id-1')
    expect(onScreensRead(s, three)).toEqual({ open: true, widened: false, shown: 'id-3', seen: 3 })
  })

  it('opens again after Show page', () => {
    const s = closePanel(openAt(onScreensRead(PANEL_START, two), 'id-2'))
    expect(onScreensRead(s, three)).toMatchObject({ open: true, shown: 'id-3', seen: 3 })
  })

  it('changes nothing when the newest is the one already seen (a replayed finish)', () => {
    const s = onScreensRead(PANEL_START, two)
    expect(onScreensRead(s, two)).toBe(s)
    const closed = closePanel(openAt(s, 'id-1'))
    expect(onScreensRead(closed, two)).toBe(closed)
  })

  it('reads an empty list as seen 0, so the next screen 1 opens', () => {
    const reset = onScreensRead(PANEL_START, [])
    expect(reset).toEqual({ open: false, widened: false, shown: null, seen: 0 })
    expect(onScreensRead(reset, one)).toEqual({ open: true, widened: false, shown: 'id-1', seen: 1 })
  })

  it('takes the newest by number whatever the list order', () => {
    expect(onScreensRead(PANEL_START, [screen(2), screen(1)]).seen).toBe(2)
  })

  it('drops the panel when the list falls behind what was seen (the chat was reset)', () => {
    const s = openAt(onScreensRead(PANEL_START, three), 'id-3')
    expect(onScreensRead(s, [])).toEqual({ open: false, widened: false, shown: null, seen: 0 })
  })

  it('keeps the panel widened when it opens a new screen while open', () => {
    const s = toggleWiden(openAt(onScreensRead(PANEL_START, one), 'id-1'))
    expect(onScreensRead(s, two)).toMatchObject({ open: true, widened: true, shown: 'id-2' })
  })
})

describe('openAt and openNewest', () => {
  it('opens at the named screen', () => {
    expect(openAt(PANEL_START, 'id-1')).toMatchObject({ open: true, shown: 'id-1' })
  })

  it('opens at the newest screen, and does nothing for none', () => {
    expect(openNewest(PANEL_START, three)).toMatchObject({ open: true, shown: 'id-3' })
    expect(openNewest(PANEL_START, [])).toBe(PANEL_START)
  })
})

describe('closePanel and toggleWiden', () => {
  it('closePanel ends widened', () => {
    const s = toggleWiden(openAt(PANEL_START, 'id-1'))
    expect(s.widened).toBe(true)
    expect(closePanel(s)).toMatchObject({ open: false, widened: false })
  })

  it('toggleWiden flips an open panel and leaves a closed one', () => {
    const s = openAt(PANEL_START, 'id-1')
    expect(toggleWiden(toggleWiden(s))).toEqual(s)
    expect(toggleWiden(PANEL_START)).toBe(PANEL_START)
  })
})

describe('step', () => {
  it('moves to the previous and next screen', () => {
    const s = openAt(PANEL_START, 'id-2')
    expect(step(s, three, -1).shown).toBe('id-1')
    expect(step(s, three, 1).shown).toBe('id-3')
  })

  it('stops at both ends', () => {
    const first = openAt(PANEL_START, 'id-1')
    const last = openAt(PANEL_START, 'id-3')
    expect(step(first, three, -1)).toBe(first)
    expect(step(last, three, 1)).toBe(last)
  })

  it('does nothing when the shown screen is not in the list', () => {
    const s = openAt(PANEL_START, 'gone')
    expect(step(s, three, 1)).toBe(s)
    expect(step(PANEL_START, three, 1)).toBe(PANEL_START)
  })
})

describe('screenForTitle', () => {
  it('returns the newer of two screens with the same title', () => {
    const list = [screen(1, 'Layout'), screen(2, 'Other'), screen(3, 'Layout')]
    expect(screenForTitle(list, 'Layout')).toBe('id-3')
  })

  it('returns null for none', () => {
    expect(screenForTitle(two, 'Missing')).toBeNull()
    expect(screenForTitle([], 'Layout')).toBeNull()
  })
})
