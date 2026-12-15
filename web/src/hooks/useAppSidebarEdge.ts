import { useEffect, useState } from 'react'
import { useLocation } from 'react-router-dom'

/**
 * The right edge, in CSS pixels, of the desktop app sidebar (the element marked `data-app-sidebar`), or 0
 * when the page has none, which is also what a sidebar hidden below `sm` measures. It re-measures when the
 * sidebar's own size changes (collapsing it), when the window resizes and when the route changes (a page
 * may bring its own sidebar, or none).
 */
export function useAppSidebarEdge(): number {
  const { pathname } = useLocation()
  const [edge, setEdge] = useState(0)

  useEffect(() => {
    const el = document.querySelector('[data-app-sidebar]')
    const measure = () => setEdge(el ? Math.max(0, Math.round(el.getBoundingClientRect().right)) : 0)
    measure()
    window.addEventListener('resize', measure)
    const observer = el ? new ResizeObserver(measure) : null
    if (el) observer?.observe(el)
    return () => {
      window.removeEventListener('resize', measure)
      observer?.disconnect()
    }
  }, [pathname])

  return edge
}
