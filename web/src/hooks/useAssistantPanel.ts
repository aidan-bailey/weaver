import { useContext, useEffect } from 'react'
import { AssistantContext, type AssistantContextValue, type AssistantPageExtras } from '@/contexts/assistantPanelContext'

const closed: AssistantContextValue = {
  open: false,
  setOpen: () => {},
  toggle: () => {},
  available: false,
  extras: {},
  setExtras: () => {},
}

/** The panel's state; closed and unavailable outside an AssistantProvider. */
export function useAssistantPanel(): Omit<AssistantContextValue, 'setExtras'> {
  return useContext(AssistantContext) ?? closed
}

/** Lets a page add what the URL alone does not say (the active saved search). */
export function useAssistantPageExtras(extras: AssistantPageExtras): void {
  const setExtras = useContext(AssistantContext)?.setExtras
  const savedSearchId = extras.savedSearchId
  useEffect(() => {
    if (!setExtras) return
    setExtras({ savedSearchId })
    return () => setExtras({})
  }, [setExtras, savedSearchId])
}
