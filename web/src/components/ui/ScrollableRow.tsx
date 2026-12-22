import { useRef, useState, useEffect, useCallback, forwardRef, type ReactNode } from 'react'
import { ChevronLeft, ChevronRight } from 'lucide-react'

interface ScrollableRowProps {
  children: ReactNode
  className?: string
  /** Extra classes on the inner scrollable container, e.g. 'pr-6' for right padding */
  contentClassName?: string
  /** Tailwind gradient from-* class for the background, e.g. 'from-white dark:from-gray-800' */
  gradientFrom?: string
  /**
   * For a row of links: whenever this changes (pass the location's pathname) and the current link
   * (`aria-current="page"`) isn't whole in view, the row scrolls sideways until it is in the middle. A link in view
   * stays put, so a double click never lands on its neighbour. Only the row moves, never the page.
   */
  revealCurrentOn?: string
}

/** The width of the fade at either end (w-5), at the largest font size: a link under it isn't whole in view. */
const FADE = 25

export const ScrollableRow = forwardRef<HTMLDivElement, ScrollableRowProps>(function ScrollableRow({ children, className = '', contentClassName = '', gradientFrom = 'from-white dark:from-gray-800', revealCurrentOn }, forwardedRef) {
  const ref = useRef<HTMLDivElement>(null)
  const [canScrollLeft, setCanScrollLeft] = useState(false)
  const [canScrollRight, setCanScrollRight] = useState(false)

  const checkScroll = useCallback(() => {
    const el = ref.current
    if (!el) return
    // Right to left, the row starts at its right end and scrollLeft runs from 0 to negative.
    const rtl = getComputedStyle(el).direction === 'rtl'
    const done = Math.abs(el.scrollLeft)
    const before = done > 1
    const after = done + el.clientWidth < el.scrollWidth - 1
    setCanScrollLeft(rtl ? after : before)
    setCanScrollRight(rtl ? before : after)
  }, [])

  // What the row holds can outgrow it while the row's own box stays the same: a count that loads late, a new tab.
  useEffect(() => {
    checkScroll()
    const el = ref.current
    if (!el) return
    const sizes = new ResizeObserver(checkScroll)
    const observe = () => {
      sizes.disconnect()
      sizes.observe(el)
      for (const child of el.children) sizes.observe(child)
    }
    observe()
    const children = new MutationObserver(observe)
    children.observe(el, { childList: true })
    return () => {
      children.disconnect()
      sizes.disconnect()
    }
  }, [checkScroll])

  useEffect(() => {
    const el = ref.current
    if (revealCurrentOn === undefined || !el) return
    const current = el.querySelector('[aria-current="page"]')
    if (!current) return
    const row = el.getBoundingClientRect()
    const link = current.getBoundingClientRect()
    if (link.left >= row.left + FADE && link.right <= row.right - FADE) return
    el.scrollLeft += link.left + link.width / 2 - (row.left + row.width / 2)
    checkScroll()
  }, [revealCurrentOn, checkScroll])

  return (
    <div ref={forwardedRef} className={`relative isolate ${className}`}>
      {canScrollLeft && (
        <>
          <span className={`absolute left-0 top-0 bottom-0 w-5 bg-gradient-to-r ${gradientFrom} to-transparent z-10 pointer-events-none`} />
          <ChevronLeft className="absolute left-0 top-1/2 -translate-y-1/2 w-3.5 h-3.5 text-gray-400 dark:text-gray-500 z-20 pointer-events-none" />
        </>
      )}
      <div
        ref={ref}
        className={`flex items-center gap-2 overflow-x-auto scrollbar-none ${contentClassName}`}
        onScroll={checkScroll}
      >
        {children}
      </div>
      {canScrollRight && (
        <>
          <span className={`absolute right-0 top-0 bottom-0 w-5 bg-gradient-to-l ${gradientFrom} to-transparent z-10 pointer-events-none`} />
          <ChevronRight className="absolute right-0 top-1/2 -translate-y-1/2 w-3.5 h-3.5 text-gray-400 dark:text-gray-500 z-20 pointer-events-none" />
        </>
      )}
    </div>
  )
})
