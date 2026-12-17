// Pure placement arithmetic for the fixed-position Tooltip (web/src/components/ui/Tooltip.tsx).

export type TooltipSide = 'top' | 'bottom' | 'left' | 'right'

/** The space between the trigger and the tooltip. */
const GAP = 6
/** How far the tooltip keeps from each edge of the viewport. */
const EDGE = 4

interface Rect {
  top: number
  left: number
  width: number
  height: number
}

interface Size {
  width: number
  height: number
}

/**
 * Where a fixed tooltip goes: GAP away from the trigger on its side, centred on the trigger along that side, then
 * kept EDGE px inside the viewport. size is the box as measured; maxWidth, its cap, bounds the width, so a box
 * measured wider than it draws is still centred at its drawn width.
 */
export function tooltipPlacement(trigger: Rect, size: Size, side: TooltipSide, viewport: Size, maxWidth?: number): { top: number; left: number } {
  const tw = maxWidth === undefined ? size.width : Math.min(size.width, maxWidth)
  const th = size.height
  const centreX = trigger.left + trigger.width / 2
  const centreY = trigger.top + trigger.height / 2

  let top: number
  let left: number
  switch (side) {
    case 'top':
      top = trigger.top - th - GAP
      left = centreX - tw / 2
      break
    case 'bottom':
      top = trigger.top + trigger.height + GAP
      left = centreX - tw / 2
      break
    case 'left':
      top = centreY - th / 2
      left = trigger.left - tw - GAP
      break
    case 'right':
      top = centreY - th / 2
      left = trigger.left + trigger.width + GAP
      break
  }

  return {
    top: Math.max(EDGE, Math.min(top, viewport.height - th - EDGE)),
    left: Math.max(EDGE, Math.min(left, viewport.width - tw - EDGE)),
  }
}
