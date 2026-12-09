import { useContext, useEffect } from 'react'
import { AssistantContext, type AssistantContextValue, type AssistantPageExtras } from '@/contexts/assistantPanelContext'
import { initialTabState } from '@/utils/assistantTabs'

const NO_UNREAD: ReadonlySet<string> = new Set()

const closed: AssistantContextValue = {
  open: false,
  setOpen: () => {},
  toggle: () => {},
  available: false,
  extras: {},
  setExtras: () => {},
  tabs: [],
  tabState: initialTabState,
  selectTab: () => {},
  pickItem: () => Promise.resolve(),
  listOpen: false,
  setListOpen: () => {},
  toggleList: () => {},
  closeTab: () => Promise.resolve(),
  adoptDraft: () => {},
  unread: NO_UNREAD,
  generalId: null,
  tabsError: null,
  retryTabs: () => {},
  prefill: null,
  openWithPrefill: () => {},
  clearPrefill: () => {},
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
