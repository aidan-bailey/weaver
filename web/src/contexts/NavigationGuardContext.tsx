import { createContext, useContext, useCallback, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import type { ReactNode, MutableRefObject } from 'react'

type NavigateOptions = { state?: unknown }

interface NavigationGuardContextValue {
  /** Ref to a guard function — return true to block navigation */
  guardRef: MutableRefObject<(() => boolean) | null>
  /** Ref to a callback invoked when the user cancels (keeps editing) */
  cancelCallbackRef: MutableRefObject<(() => void) | null>
  /** Navigate only if no guard blocks; otherwise store the pending path and options */
  guardedNavigate: (path: string, options?: NavigateOptions) => void
  /** The path that was blocked (null if none) */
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
  const [pendingPath, setPendingPath] = useState<string | null>(null)
  const pendingOptionsRef = useRef<NavigateOptions | undefined>(undefined)

  const guardedNavigate = useCallback((path: string, options?: NavigateOptions) => {
    if (guardRef.current?.()) {
      pendingOptionsRef.current = options
      setPendingPath(path)
    } else {
      navigate(path, options)
    }
  }, [navigate])

  const confirmNavigation = useCallback(() => {
    const path = pendingPath
    const options = pendingOptionsRef.current
    pendingOptionsRef.current = undefined
    setPendingPath(null)
    if (path) navigate(path, options)
  }, [pendingPath, navigate])

  const cancelNavigation = useCallback(() => {
    pendingOptionsRef.current = undefined
    setPendingPath(null)
    cancelCallbackRef.current?.()
  }, [])

  return (
    <NavigationGuardContext.Provider value={{ guardRef, cancelCallbackRef, guardedNavigate, pendingPath, confirmNavigation, cancelNavigation }}>
      {children}
    </NavigationGuardContext.Provider>
  )
}

export function useNavigationGuard() {
  const ctx = useContext(NavigationGuardContext)
  if (!ctx) throw new Error('useNavigationGuard must be used within NavigationGuardProvider')
  return ctx
}
