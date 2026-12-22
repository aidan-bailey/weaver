import { useEffect, useRef } from 'react'
import { useLocation } from 'react-router-dom'

/**
 * A ref for a sidebar's scrolling list that keeps the current page's row in view: on a short window the
 * list scrolls, and a page opened another way (the command palette, a link) may have its row out of sight.
 * Only the list moves, never the page. Pass `open` for a list that is drawn only while its menu is open.
 */
export function useRevealActiveNavRow(open = true) {
  const ref = useRef<HTMLDivElement>(null)
  const { pathname } = useLocation()
  useEffect(() => {
    const list = ref.current
    const active = list?.querySelector('[aria-current="page"]')
    if (!list || !active) return
    const box = list.getBoundingClientRect()
    const row = active.getBoundingClientRect()
    if (row.top < box.top) list.scrollTop -= box.top - row.top
    else if (row.bottom > box.bottom) list.scrollTop += row.bottom - box.bottom
  }, [pathname, open])
  return ref
}
