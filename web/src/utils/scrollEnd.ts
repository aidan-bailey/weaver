// Where the reader is in a pane that follows its end, as rules over what the browser reports of the pane.

/** A reader this close to the end (px) is at it. */
const END_MARGIN = 48

type Pane = Pick<HTMLElement, 'scrollTop' | 'clientHeight' | 'scrollHeight'>

export interface Metrics {
  atBottom: boolean
  fromBottom: number
  top: number
  height: number
}

export function measure(el: Pane): Metrics {
  return {
    atBottom: el.scrollTop + el.clientHeight >= el.scrollHeight - END_MARGIN,
    fromBottom: el.scrollHeight - el.scrollTop,
    top: el.scrollTop,
    height: el.clientHeight,
  }
}

/**
 * Whether the pane itself became lower, as when the box below it grows, since a reader was measured at its end: no
 * scroll event comes of that, and they are to be put back there. A pane that is hidden has no height.
 */
export function shrankFromEnd(last: Metrics, el: Pane): boolean {
  return last.atBottom && el.clientHeight > 0 && el.clientHeight < last.height
}

/**
 * Scrolls the pane, `last` being where its reader was, and says where they are now: at its `end`, as far `fromBottom` as
 * before (a page landed above), or `here`, unmoved. A pane that is hidden has no size, which reads as being at the end:
 * it is not scrolled or measured, and what was known of the reader stands, but for one sent to the end.
 */
export function place(el: Pane, last: Metrics, to: 'end' | 'fromBottom' | 'here'): Metrics {
  if (el.clientHeight === 0) {
    return to === 'end' ? { atBottom: true, fromBottom: 0, top: Number.MAX_SAFE_INTEGER, height: 0 } : last
  }
  if (to === 'end') el.scrollTop = el.scrollHeight
  else if (to === 'fromBottom') el.scrollTop = el.scrollHeight - last.fromBottom
  return measure(el)
}
