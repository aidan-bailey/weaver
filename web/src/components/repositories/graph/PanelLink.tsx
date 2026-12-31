import { useEffect, useRef, type ComponentProps, type ReactNode } from 'react'
import { Link, useLocation, useNavigationType } from 'react-router-dom'

const FROM_PANEL = { fromPanel: true }

/** A link in the panel to another group or node; the heading of the panel it opens takes the focus. */
export function PanelLink(props: Omit<ComponentProps<typeof Link>, 'state'>) {
  return <Link {...props} state={FROM_PANEL} />
}

/**
 * The name of what the panel shows. Following a link in the panel removes that link, and the focus
 * with it, so the heading that comes in its place takes it. It leaves the focus alone when the page
 * came here any other way (a click in the drawing, Find, Back, a load), or when the reader has moved
 * on to something else before the answer came.
 */
export function PanelHeading({ children }: { children: ReactNode }) {
  const heading = useRef<HTMLHeadingElement>(null)
  const { state } = useLocation()
  // Back and a reload bring the entry's state again, but not as a push.
  const followed = useNavigationType() === 'PUSH' && (state as Partial<typeof FROM_PANEL> | null)?.fromPanel === true
  const takesFocus = useRef(followed)
  useEffect(() => {
    const el = heading.current
    if (!el || !takesFocus.current || document.activeElement !== document.body) return
    // Browsers differ in whether focus() brings out a heading that the title row covers, so the page scrolls itself,
    // and only when the heading can't be seen.
    el.focus({ preventScroll: true })
    const box = el.getBoundingClientRect()
    const seen = document.elementFromPoint(box.left + box.width / 2, box.top + box.height / 2)
    if (!el.contains(seen)) el.scrollIntoView({ block: 'start' })
  }, [])

  return (
    <h3
      ref={heading}
      tabIndex={-1}
      className="below-sticky-header rounded text-sm font-semibold text-gray-900 [overflow-wrap:anywhere] focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500 dark:text-gray-100"
    >
      {children}
    </h3>
  )
}
