import { createContext, useContext, useState, useEffect, useCallback } from 'react'
import type { ReactNode } from 'react'
import { usePreference, useSetPreference } from '@/hooks/usePreferences'
import { useAuth } from '@/contexts/AuthContext'

export type Layout = 'centered' | 'expanded'

interface LayoutContextValue {
  layout: Layout
  setLayout: (layout: Layout) => void
  containerClass: (expandable?: boolean) => string
}

// px-4 sm:px-6 lg:px-8, kept clear of a landscape phone's side insets (--safe-left and --safe-right).
const CONTAINER_PADDING =
  'pl-[max(1rem,var(--safe-left))] pr-[max(1rem,var(--safe-right))] ' +
  'sm:pl-[max(1.5rem,var(--safe-left))] sm:pr-[max(1.5rem,var(--safe-right))] ' +
  'lg:pl-[max(2rem,var(--safe-left))] lg:pr-[max(2rem,var(--safe-right))]'

const LAYOUT_KEY = 'weaver_layout'
const LayoutContext = createContext<LayoutContextValue | null>(null)

function isValidLayout(v: unknown): v is Layout {
  return v === 'centered' || v === 'expanded'
}

function getStoredLayout(): Layout {
  const stored = localStorage.getItem(LAYOUT_KEY)
  if (isValidLayout(stored)) return stored
  return 'expanded'
}

export function LayoutProvider({ children }: { children: ReactNode }) {
  const { user } = useAuth()
  const [layout, setLayoutState] = useState<Layout>(getStoredLayout)

  const { data: apiLayout } = usePreference<string>(user ? 'layout' : '')
  const setPreferenceMutation = useSetPreference()

  // Sync API layout to local state on load
  useEffect(() => {
    if (isValidLayout(apiLayout)) {
      setLayoutState(apiLayout)
      localStorage.setItem(LAYOUT_KEY, apiLayout)
    }
  }, [apiLayout])

  const setLayout = useCallback(
    (newLayout: Layout) => {
      setLayoutState(newLayout)
      localStorage.setItem(LAYOUT_KEY, newLayout)
      if (user) {
        setPreferenceMutation.mutate({ key: 'layout', value: newLayout })
      }
    },
    [user, setPreferenceMutation],
  )

  const containerClass = useCallback(
    (expandable = false) => {
      if (expandable && layout === 'expanded') {
        return CONTAINER_PADDING
      }
      return `max-w-7xl mx-auto ${CONTAINER_PADDING}`
    },
    [layout],
  )

  return (
    <LayoutContext.Provider value={{ layout, setLayout, containerClass }}>
      {children}
    </LayoutContext.Provider>
  )
}

export function useLayout() {
  const ctx = useContext(LayoutContext)
  if (!ctx) throw new Error('useLayout must be used within LayoutProvider')
  return ctx
}
