import type { MouseEvent } from 'react'

/**
 * Opens a URL in a new browser tab/window without exposing window.opener.
 */
export function openInNewWindow(url: string): void {
  window.open(url, '_blank', 'noopener,noreferrer')
}

function isNestedInteractiveTarget(target: EventTarget | null, currentTarget: EventTarget | null): boolean {
  const el = target as { closest?: (selector: string) => unknown } | null
  if (!el || typeof el.closest !== 'function') return false
  const interactive = el.closest('a, button, input, select, textarea')
  return interactive !== null && interactive !== currentTarget
}

/**
 * Returns `onMouseDown` and `onAuxClick` handlers that invoke `onMiddleClick`
 * when the user presses mouse 3 (middle button, `button === 1`) on an element,
 * while suppressing browser autoscroll and ignoring clicks on nested interactive controls.
 */
export function middleClickProps(onMiddleClick?: () => void): {
  onMouseDown?: (e: MouseEvent) => void
  onAuxClick?: (e: MouseEvent) => void
} {
  if (!onMiddleClick) return {}
  return {
    onMouseDown: (e: MouseEvent) => {
      if (e.button === 1 && !isNestedInteractiveTarget(e.target, e.currentTarget)) {
        e.preventDefault()
      }
    },
    onAuxClick: (e: MouseEvent) => {
      if (e.button !== 1) return
      if (isNestedInteractiveTarget(e.target, e.currentTarget)) return
      e.preventDefault()
      e.stopPropagation()
      onMiddleClick()
    },
  }
}

/**
 * True for an unmodified left click on a link: the one click an app handler
 * should take over. A modified or middle click is left to the browser, which
 * opens the link's `href` in a new tab.
 */
export function isPlainLeftClick(e: MouseEvent): boolean {
  return e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey
}
