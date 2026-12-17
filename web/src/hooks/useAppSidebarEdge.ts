import { useEffect, useState } from 'react'
import { useLocation } from 'react-router-dom'

/**
 * The right edge, in CSS pixels, of the desktop app sidebar (the element marked `data-app-sidebar`), or 0
 * when the page has none, which is also what a sidebar hidden below `sm` measures. It re-measures when the
 * sidebar's own size changes (collapsing it), when the window resizes, when the route changes (a page
 * may bring its own sidebar, or none) and when the sidebar that is mounted changes without a route change
 * (one that mounts after its page's first render, or is swapped for another).
 */
export function useAppSidebarEdge(): number {
  const { pathname } = useLocation()
  const [edge, setEdge] = useState(0)

  useEffect(() => {
    let el: Element | null = null
    let resizeObserver: ResizeObserver | null = null
    const measure = () => setEdge(el ? Math.max(0, Math.round(el.getBoundingClientRect().right)) : 0)
    /** Looks the sidebar up again; true when it is another element than the one measured. */
    const find = () => {
      const found = document.querySelector('[data-app-sidebar]')
      if (found === el) return false
      resizeObserver?.disconnect()
      el = found
      resizeObserver = el ? new ResizeObserver(measure) : null
      if (el) resizeObserver?.observe(el)
      return true
    }
    find()
    measure()
    window.addEventListener('resize', measure)
    // The element the app mounts into (main.tsx); every sidebar is somewhere below it. The lookup is a
    // selector match, and the measure, a layout read, runs only when the match changed.
    const mutationObserver = new MutationObserver(() => {
      if (find()) measure()
    })
    mutationObserver.observe(document.getElementById('root') ?? document.body, { childList: true, subtree: true })
    return () => {
      window.removeEventListener('resize', measure)
      resizeObserver?.disconnect()
      mutationObserver.disconnect()
    }
  }, [pathname])

  return edge
}
