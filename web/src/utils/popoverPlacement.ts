/** A rectangle in viewport pixels, as `getBoundingClientRect` gives it. */
export interface Box {
  top: number
  right: number
  bottom: number
  left: number
}

/** A `position: fixed` popover's box; `maxHeight` is set only when neither side of the trigger has room. */
export interface PopoverPlacement {
  top: number
  left: number
  width: number
  maxHeight?: number
}

export interface PopoverPlacementOptions {
  /** The popover is as wide as its trigger, and at least this wide. */
  minWidth: number
  /** Between the trigger and the popover. */
  gap: number
  /** Kept free inside each edge of the bounds. */
  inset: number
  /** Prefer the space above the trigger to the space below it. */
  above?: boolean
}

/**
 * Places a popover of natural height `height` against its trigger: right-aligned to the trigger (so a
 * popover wider than it grows left), below it, or above it when only above has room (with `above`, the
 * other way round), and else on the roomier side with its height capped. It stays inside `bounds` (the
 * viewport, or a dialog's sides).
 */
export function placePopover(trigger: Box, height: number, bounds: Box, { minWidth, gap, inset, above = false }: PopoverPlacementOptions): PopoverPlacement {
  const width = Math.min(Math.max(trigger.right - trigger.left, minWidth), bounds.right - bounds.left - 2 * inset)
  const left = Math.max(Math.min(trigger.right, bounds.right - inset) - width, bounds.left + inset)

  const below = trigger.bottom + gap
  const roomBelow = bounds.bottom - inset - below
  const roomAbove = trigger.top - gap - (bounds.top + inset)
  const fitsBelow = height <= roomBelow
  if (height <= roomAbove && (above || !fitsBelow)) return { top: trigger.top - gap - height, left, width }
  if (fitsBelow) return { top: below, left, width }
  if (above ? roomBelow > roomAbove : roomBelow >= roomAbove) return { top: below, left, width, maxHeight: roomBelow }
  return { top: trigger.top - gap - roomAbove, left, width, maxHeight: roomAbove }
}
