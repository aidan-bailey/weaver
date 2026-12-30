import { useEffect, useLayoutEffect, useRef, useState, type RefObject } from 'react'
import { placePopover, type PopoverPlacement, type PopoverPlacementOptions } from '@/utils/popoverPlacement'

interface AnchoredPopoverOptions extends PopoverPlacementOptions {
  /** The most the popover's own styles let it grow, in px. */
  maxHeight?: number
}

/**
 * Places a popover that is portalled to the body and fixed against its anchor: a message box may sit in a scroller (the
 * dock's pin), which would clip it. It is placed before the first paint, and again whenever the anchor has moved or the
 * popover's height has changed. That is looked for each frame while it is open: rows arriving above the box move the
 * anchor with no scroll or resize, and new content can change the height. An anchor hidden by an ancestor takes its
 * popover with it: `onHidden` closes it. `options` must be the same object on each render.
 */
export function useAnchoredPopover(
  anchor: RefObject<HTMLElement | null> | undefined,
  popover: RefObject<HTMLElement | null>,
  shown: boolean,
  options: AnchoredPopoverOptions,
  onHidden: () => void,
): PopoverPlacement | null {
  const [placement, setPlacement] = useState<PopoverPlacement | null>(null)
  const hidden = useRef(onHidden)
  useEffect(() => {
    hidden.current = onHidden
  })
  useLayoutEffect(() => {
    const at = anchor?.current
    const el = popover.current
    if (!shown || !at || !el) return
    let placedFor = ''
    let frame = 0
    const follow = () => {
      if (at.getClientRects().length === 0) {
        hidden.current()
        return
      }
      const trigger = at.getBoundingClientRect()
      const viewport = document.documentElement
      const bounds = { top: 0, bottom: viewport.clientHeight, left: 0, right: viewport.clientWidth }
      // The natural height: the content's, though capped, plus the borders.
      const height = Math.min(el.scrollHeight + el.offsetHeight - el.clientHeight, options.maxHeight ?? Infinity)
      const now = [trigger.top, trigger.left, trigger.right, height, bounds.bottom, bounds.right].join()
      if (now !== placedFor) {
        placedFor = now
        setPlacement(placePopover(trigger, height, bounds, options))
      }
      frame = requestAnimationFrame(follow)
    }
    follow()
    return () => {
      cancelAnimationFrame(frame)
      setPlacement(null)
    }
  }, [shown, anchor, popover, options])
  return placement
}
