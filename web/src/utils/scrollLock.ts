/** The one style a lock changes; `document.body.style` in the app. */
interface OverflowStyle {
  overflow: string
}

/**
 * A lock on the page's scrolling that several overlays can hold at once: the first hold hides the
 * overflow, the last release puts back what was there. Each hold's release works once.
 */
export function createScrollLock(style: () => OverflowStyle): () => () => void {
  let holds = 0
  let previous = ''
  return () => {
    if (holds === 0) {
      previous = style().overflow
      style().overflow = 'hidden'
    }
    holds++
    let released = false
    return () => {
      if (released) return
      released = true
      holds--
      if (holds === 0) style().overflow = previous
    }
  }
}

/**
 * Stops the page behind an overlay from scrolling until the returned function is called. The body's
 * overflow reaches the window, which is the page's scroller, and sticky chrome keeps working.
 */
export const lockPageScroll = createScrollLock(() => document.body.style)
