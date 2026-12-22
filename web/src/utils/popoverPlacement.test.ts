import { describe, expect, it } from 'vitest'
import { placePopover, type Box } from './popoverPlacement'

/** A 1280x720 window. */
const viewport: Box = { top: 0, right: 1280, bottom: 720, left: 0 }
const options = { minWidth: 256, gap: 4, inset: 8 }

/** A 208px-wide trigger at the right of the item sidebar, its bottom at `bottom`. */
function sidebarTrigger(bottom: number): Box {
  return { top: bottom - 40, right: 1225, bottom, left: 1017 }
}

describe('placePopover', () => {
  it('opens below the trigger when it fits there', () => {
    expect(placePopover(sidebarTrigger(300), 200, viewport, options)).toEqual({ top: 304, left: 969, width: 256 })
  })

  it('opens above the trigger when only above has room', () => {
    // Below: 720 - 8 - 604 = 108px; above: 560 - 4 - 8 = 548px.
    expect(placePopover(sidebarTrigger(600), 300, viewport, options)).toEqual({ top: 256, left: 969, width: 256 })
  })

  it('caps the height on the roomier side when neither side has room', () => {
    // Below: 720 - 8 - 404 = 308px; above: 360 - 4 - 8 = 348px.
    expect(placePopover(sidebarTrigger(400), 500, viewport, options)).toEqual({ top: 8, left: 969, width: 256, maxHeight: 348 })
    // Below: 720 - 8 - 304 = 408px; above: 260 - 4 - 8 = 248px.
    expect(placePopover(sidebarTrigger(300), 500, viewport, options)).toEqual({ top: 304, left: 969, width: 256, maxHeight: 408 })
  })

  it('keeps a trigger wider than the minimum width', () => {
    const trigger: Box = { top: 100, right: 900, bottom: 140, left: 500 }
    expect(placePopover(trigger, 200, viewport, options)).toEqual({ top: 144, left: 500, width: 400 })
  })

  it('stays inside the bounds when right alignment would cross their left edge', () => {
    const dialog: Box = { top: 0, right: 400, bottom: 720, left: 100 }
    const trigger: Box = { top: 100, right: 300, bottom: 140, left: 120 }
    expect(placePopover(trigger, 200, dialog, options)).toEqual({ top: 144, left: 108, width: 256 })
  })

  it('narrows to the bounds and stays inside their right edge', () => {
    const narrow: Box = { top: 0, right: 240, bottom: 720, left: 0 }
    const trigger: Box = { top: 100, right: 250, bottom: 140, left: 100 }
    expect(placePopover(trigger, 200, narrow, options)).toEqual({ top: 144, left: 8, width: 224 })
  })

  describe('preferring the space above', () => {
    const above = { ...options, above: true }

    it('opens above the trigger when it fits there, though below has room too', () => {
      expect(placePopover(sidebarTrigger(400), 200, viewport, above)).toEqual({ top: 156, left: 969, width: 256 })
    })

    it('opens below the trigger when only below has room', () => {
      // Above: 60 - 4 - 8 = 48px; below: 720 - 8 - 104 = 608px.
      expect(placePopover(sidebarTrigger(100), 300, viewport, above)).toEqual({ top: 104, left: 969, width: 256 })
    })

    it('caps the height on the roomier side, above when they are even', () => {
      // Below: 720 - 8 - 384 = 328px; above: 340 - 4 - 8 = 328px.
      expect(placePopover(sidebarTrigger(380), 500, viewport, above)).toEqual({ top: 8, left: 969, width: 256, maxHeight: 328 })
      // Below: 720 - 8 - 304 = 408px; above: 260 - 4 - 8 = 248px.
      expect(placePopover(sidebarTrigger(300), 500, viewport, above)).toEqual({ top: 304, left: 969, width: 256, maxHeight: 408 })
    })
  })
})
