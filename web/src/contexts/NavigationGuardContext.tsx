import { createContext, useContext, useCallback, useRef, useState } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import type { MouseEvent, ReactNode, MutableRefObject } from 'react'
import { isPlainLeftClick } from '@/utils/middleClick'

interface NavigateOptions {
  state?: unknown
  /** Runs right before the navigation, so not at all when the reader stays. */
  before?: () => void
}

interface NavigationGuardContextValue {
  /** Ref to a guard function — return true to block navigation */
  guardRef: MutableRefObject<(() => boolean) | null>
  /** Ref to a callback invoked when the user cancels (keeps editing) */
  cancelCallbackRef: MutableRefObject<(() => void) | null>
  /**
   * Navigate, unless a guard blocks: then store the path and options until the reader decides. A target on the page
   * already open (another comment of the same item) leaves nothing, so it never asks.
   */
  guardedNavigate: (path: string, options?: NavigateOptions) => void
  /**
   * For the `onClickCapture` of an area whose links must ask too: holds a plain click on a link into the app while a
   * guard blocks, and says whether it did. Capture runs before Link's own handler, which skips a prevented click.
   */
  guardLinkClick: (e: MouseEvent) => boolean
  /** The path that was blocked (null if none, or once the page that asked is gone) */
  pendingPath: string | null
  /** Confirm the pending navigation — navigates and clears */
  confirmNavigation: () => void
  /** Cancel the pending navigation — clears and runs cancel callback */
  cancelNavigation: () => void
}

const NavigationGuardContext = createContext<NavigationGuardContextValue | null>(null)

export function NavigationGuardProvider({ children }: { children: ReactNode }) {
  const navigate = useNavigate()
  const guardRef = useRef<(() => boolean) | null>(null)
  const cancelCallbackRef = useRef<(() => void) | null>(null)
  const { pathname } = useLocation()
  const [held, setHeld] = useState<{ path: string; options?: NavigateOptions; from: string } | null>(null)
  // The question belongs to the page that asked. The browser's Back takes both away, and the next page must not go on
  // to the target. Cleared while rendering: that page's own effects run before any of this component's.
  if (held && held.from !== pathname) setHeld(null)

  const go = useCallback((path: string, options?: NavigateOptions) => {
    options?.before?.()
    navigate(path, { state: options?.state })
  }, [navigate])

  const guardedNavigate = useCallback((path: string, options?: NavigateOptions) => {
    const leavesPage = new URL(path, window.location.href).pathname !== window.location.pathname
    if (leavesPage && guardRef.current?.()) {
      setHeld({ path, options, from: pathname })
    } else {
      go(path, options)
    }
  }, [go, pathname])

  const guardLinkClick = useCallback((e: MouseEvent) => {
    if (!guardRef.current?.() || !isPlainLeftClick(e)) return false
    const a = (e.target as Element).closest?.('a[href]') as HTMLAnchorElement | null
    if (!a || (a.target && a.target !== '_self') || a.hasAttribute('download')) return false
    if (a.origin !== window.location.origin || a.pathname.startsWith('/api/') || a.pathname === window.location.pathname) return false
    e.preventDefault()
    guardedNavigate(a.pathname + a.search + a.hash)
    return true
  }, [guardedNavigate])

  const confirmNavigation = useCallback(() => {
    setHeld(null)
    if (held) go(held.path, held.options)
  }, [held, go])

  const cancelNavigation = useCallback(() => {
    setHeld(null)
    cancelCallbackRef.current?.()
  }, [])

  return (
    <NavigationGuardContext.Provider value={{ guardRef, cancelCallbackRef, guardedNavigate, guardLinkClick, pendingPath: held?.path ?? null, confirmNavigation, cancelNavigation }}>
      {children}
    </NavigationGuardContext.Provider>
  )
}

export function useNavigationGuard() {
  const ctx = useContext(NavigationGuardContext)
  if (!ctx) throw new Error('useNavigationGuard must be used within NavigationGuardProvider')
  return ctx
}
