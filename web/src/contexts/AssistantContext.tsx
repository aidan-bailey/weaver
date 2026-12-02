import { useCallback, useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { useAuth } from '@/contexts/AuthContext'
import { usePreference, useSetPreference } from '@/hooks/usePreferences'
import { usePublicSettings } from '@/hooks/useSystemSettings'
import { AssistantContext, type AssistantPageExtras } from './assistantPanelContext'

const OPEN_PREF = 'assistant_open'

/** Holds the assistant panel's open state and what pages add to its context. */
export function AssistantProvider({ children }: { children: ReactNode }) {
  const { user } = useAuth()
  const { data: settings } = usePublicSettings()
  const available = user?.global_role === 'admin' && settings?.assistant_available === true

  const { data: openPref } = usePreference<boolean>(OPEN_PREF)
  const { mutate: savePref } = useSetPreference()
  const [openLocal, setOpenLocal] = useState<boolean | null>(null)
  const open = available && (openLocal ?? openPref === true)

  const setOpen = useCallback(
    (v: boolean) => {
      setOpenLocal(v)
      savePref({ key: OPEN_PREF, value: v })
    },
    [savePref],
  )
  const toggle = useCallback(() => setOpen(!open), [open, setOpen])
  const [extras, setExtras] = useState<AssistantPageExtras>({})

  const value = useMemo(
    () => ({ open, setOpen, toggle, available, extras, setExtras }),
    [open, setOpen, toggle, available, extras],
  )
  return <AssistantContext.Provider value={value}>{children}</AssistantContext.Provider>
}
