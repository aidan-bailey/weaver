import { describe, expect, it } from 'vitest'
import { tooltipPlacement } from './tooltipPlacement'

const viewport = { width: 1280, height: 800 }
// A cost cell 40 px wide whose centre is at x = 520.
const trigger = { top: 300, left: 500, width: 40, height: 20 }

describe('tooltipPlacement', () => {
  it('centres a box measured wider than its cap on the trigger as the cap draws it', () => {
    const at = tooltipPlacement(trigger, { width: 600, height: 80 }, 'top', viewport, 420)
    expect(at.left + 420 / 2).toBe(520)
    expect(at.top).toBe(300 - 80 - 6)
  })

  it('centres a box narrower than its cap at its own width, as with no cap', () => {
    const capped = tooltipPlacement(trigger, { width: 100, height: 24 }, 'top', viewport, 420)
    expect(capped).toEqual(tooltipPlacement(trigger, { width: 100, height: 24 }, 'top', viewport))
    expect(capped).toEqual({ top: 300 - 24 - 6, left: 520 - 50 })
  })

  it('keeps a capped box 4 px inside the right edge of the viewport', () => {
    const atEdge = { ...trigger, left: 1200 }
    expect(tooltipPlacement(atEdge, { width: 600, height: 80 }, 'top', viewport, 420).left).toBe(1280 - 420 - 4)
  })

  it('keeps a box 4 px inside the left and top edges of the viewport', () => {
    const corner = { top: 10, left: 0, width: 40, height: 20 }
    expect(tooltipPlacement(corner, { width: 300, height: 60 }, 'top', viewport)).toEqual({ top: 4, left: 4 })
  })

  it('keeps a box 4 px inside the bottom edge of the viewport', () => {
    const low = { ...trigger, top: 780 }
    expect(tooltipPlacement(low, { width: 100, height: 24 }, 'bottom', viewport).top).toBe(800 - 24 - 4)
  })

  it('puts the box below, left of or right of the trigger, 6 px away and centred on it', () => {
    const size = { width: 100, height: 24 }
    expect(tooltipPlacement(trigger, size, 'bottom', viewport)).toEqual({ top: 320 + 6, left: 470 })
    expect(tooltipPlacement(trigger, size, 'left', viewport)).toEqual({ top: 310 - 12, left: 500 - 100 - 6 })
    expect(tooltipPlacement(trigger, size, 'right', viewport)).toEqual({ top: 310 - 12, left: 540 + 6 })
  })
})
