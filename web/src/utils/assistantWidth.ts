/** The assistant panel's width, in CSS pixels, before the user drags it. */
export const ASSISTANT_DEFAULT_WIDTH = 420
/** The narrowest the panel goes, so the composer keeps its buttons on one line. */
export const ASSISTANT_MIN_WIDTH = 320
/** The widest the panel goes, as a share of the viewport, so the page stays usable beside it. */
export const ASSISTANT_MAX_FRACTION = 0.6

/**
 * A usable panel width for a viewport: a stored preference that is missing or
 * not a number falls back to the default, and the result lies between the
 * minimum and 60% of the viewport, never below the default.
 */
export function clampAssistantWidth(width: unknown, viewportWidth: number): number {
  if (typeof width !== 'number' || !Number.isFinite(width)) return ASSISTANT_DEFAULT_WIDTH
  return Math.min(assistantMaxWidth(viewportWidth), Math.max(ASSISTANT_MIN_WIDTH, Math.round(width)))
}

/** The widest the panel may be on a viewport: 60% of it, never below the default. */
export function assistantMaxWidth(viewportWidth: number): number {
  return Math.max(ASSISTANT_DEFAULT_WIDTH, Math.floor(viewportWidth * ASSISTANT_MAX_FRACTION))
}

/**
 * The width while the panel's left edge is dragged from startX to x: moving
 * the edge left widens the panel.
 */
export function dragAssistantWidth(startWidth: number, startX: number, x: number, viewportWidth: number): number {
  return clampAssistantWidth(startWidth + (startX - x), viewportWidth)
}
