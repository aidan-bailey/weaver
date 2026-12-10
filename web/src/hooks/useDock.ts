import { useContext, useEffect } from 'react'
import { DockContext, type AssistantPageExtras, type DockContextValue } from '@/contexts/dockContext'
import { initialTabState } from '@/utils/assistantTabs'

const NO_UNREAD: ReadonlySet<string> = new Set()

const closed: DockContextValue = {
  halves: { assistant: false, agents: false },
  open: false,
  display: { view: 'assistant', shown: { kind: 'general' }, switchShown: false },
  rendered: false,
  savedWidth: null,
  setOpen: () => {},
  toggleAssistant: () => {},
  toggleAgents: () => {},
  chooseView: () => {},
  showAgent: () => {},
  showItem: () => {},
  listOpen: false,
  setListOpen: () => {},
  toggleList: () => {},
  pickGeneral: () => {},
  pickRow: () => Promise.resolve(),
  closeChat: () => Promise.resolve(),
  adoptDraft: () => {},
  extras: {},
  setExtras: () => {},
  tabs: [],
  tabState: initialTabState,
  unread: NO_UNREAD,
  generalId: null,
  tabsError: null,
  retryTabs: () => {},
  prefill: null,
  openWithPrefill: () => {},
  clearPrefill: () => {},
  agents: undefined,
  agentsError: null,
  getDraft: () => '',
  saveDraft: () => {},
  pinFolded: false,
  setPinFolded: () => {},
}

/** The dock's state; closed and unavailable outside a DockProvider. */
export function useDock(): Omit<DockContextValue, 'setExtras'> {
  return useContext(DockContext) ?? closed
}

/** Lets a page add what the URL alone does not say (the active saved search) to General's context. */
export function useAssistantPageExtras(extras: AssistantPageExtras): void {
  const setExtras = useContext(DockContext)?.setExtras
  const savedSearchId = extras.savedSearchId
  useEffect(() => {
    if (!setExtras) return
    setExtras({ savedSearchId })
    return () => setExtras({})
  }, [setExtras, savedSearchId])
}
