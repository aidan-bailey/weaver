/** The measures of a box that scrolls sideways. An `HTMLElement` is one. */
export type ScrollBox = Pick<HTMLElement, 'scrollLeft' | 'clientWidth' | 'scrollWidth'>

/**
 * What the box hides, in reading order: `before` what shows, and `after` it. On a right-to-left page the box
 * starts at its right end and `scrollLeft` runs from 0 to negative, so only its size says how far it has moved.
 */
export function hiddenEnds({ scrollLeft, clientWidth, scrollWidth }: ScrollBox): { before: boolean; after: boolean } {
  const done = Math.abs(scrollLeft)
  return { before: done > 1, after: done + clientWidth < scrollWidth - 1 }
}

export function isRightToLeft(el: HTMLElement): boolean {
  return getComputedStyle(el).direction === 'rtl'
}

/** What the box hides at its left and at its right, for arrows that stand on a side of the screen. */
export function hiddenSides(el: HTMLElement): { left: boolean; right: boolean } {
  const { before, after } = hiddenEnds(el)
  return isRightToLeft(el) ? { left: after, right: before } : { left: before, right: after }
}

/**
 * The `scrollLeft` at which the next column (`step` 1) or the previous one (-1) stands at the start of the box.
 * A box within a pixel of a column's start counts as on it: a smooth scroll can end a fraction short.
 */
export function columnScrollLeft(scrollLeft: number, step: 1 | -1, columnWidth: number, rtl: boolean): number {
  const done = Math.abs(scrollLeft)
  const column = step === 1 ? Math.floor((done + 1) / columnWidth) + 1 : Math.ceil((done - 1) / columnWidth) - 1
  const target = Math.max(0, column * columnWidth)
  return rtl && target > 0 ? -target : target
}
