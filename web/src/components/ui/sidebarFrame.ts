import type { MouseEvent } from 'react'

/**
 * The column inside a desktop sidebar's sticky `<nav>`. It is never taller than the room below the top
 * bar, so a short window scrolls the sidebar's list, not the page.
 */
export const SIDEBAR_COLUMN_CLASS = 'flex max-h-(--app-fill-h) flex-col'

/**
 * The part of a sidebar that scrolls when the window is too short for it: its list of pages. A scrolling
 * box clips whatever hangs out of it, so dropdowns stay outside it and its tooltips are `position: fixed`
 * (`SIDEBAR_TOOLTIP_CLASS`). The side padding leaves room for a row's focus outline.
 */
export const SIDEBAR_SCROLL_CLASS = '-mx-1 min-h-0 flex-1 overflow-y-auto overscroll-contain px-1 [scrollbar-width:thin]'

/**
 * The hover tooltip of a row (`group/nav`) inside the scrolling list, beside the row in window
 * coordinates. The row sets them with `onMouseEnter={placeSidebarTooltip}`.
 */
export const SIDEBAR_TOOLTIP_CLASS =
  'pointer-events-none fixed left-(--tip-left) top-(--tip-top) z-50 ml-2 -translate-y-1/2 rounded bg-gray-900 px-2 py-1 text-xs whitespace-nowrap text-white opacity-0 transition-opacity group-hover/nav:opacity-100 dark:bg-gray-700'

/** Points a row's tooltip at the row: to its right, level with its middle. */
export function placeSidebarTooltip(e: MouseEvent<HTMLElement>): void {
  const row = e.currentTarget.getBoundingClientRect()
  e.currentTarget.style.setProperty('--tip-left', `${row.right}px`)
  e.currentTarget.style.setProperty('--tip-top', `${row.top + row.height / 2}px`)
}
