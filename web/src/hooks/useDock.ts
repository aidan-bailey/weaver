import { useContext, useEffect } from 'react'
import {
  DockActionsContext,
  DockFrameContext,
  DockHalvesContext,
  DockListsContext,
  type AssistantPageExtras,
  type DockActions,
  type DockFrame,
  type DockLists,
} from '@/contexts/dockContext'
import { initialTabState } from '@/utils/assistantTabs'
import type { DockHalves } from '@/utils/dock'

// Outside a DockProvider the dock is closed and unavailable. Read only the hooks for what a component
// uses: each one re-renders it when its own part changes, and the lists change with every poll.

const NO_UNREAD: ReadonlySet<string> = new Set()

const closedActions: DockActions = {
  setOpen: () => {},
  toggleAssistant: () => {},
  toggleAgents: () => {},
  chooseView: () => {},
  showAgent: () => {},
  showChat: () => {},
  showItem: () => {},
  setListOpen: () => {},
  toggleList: () => {},
  pickGeneral: () => {},
  pickRow: () => Promise.resolve(),
  showPageItem: () => Promise.resolve(),
  chooseChat: () => Promise.resolve(),
  closeChats: () => Promise.resolve(),
  adoptDraft: () => {},
  setExtras: () => {},
  retryTabs: () => {},
  openWithPrefill: () => {},
  clearPrefill: () => {},
  getDraft: () => '',
  saveDraft: () => {},
  setPinFolded: () => {},
}

const closedHalves: DockHalves = { assistant: false, agents: false }

const closedFrame: DockFrame = {
  open: false,
  view: 'assistant',
  rendered: false,
  savedWidth: null,
  listOpen: false,
  pinFolded: false,
  assistantAgents: undefined,
}

const closedLists: DockLists = {
  display: { view: 'assistant', shown: { kind: 'general' }, loomTabShown: false },
  extras: {},
  tabs: [],
  tabState: initialTabState,
  unread: NO_UNREAD,
  generalId: null,
  tabsError: null,
  prefill: null,
  agents: undefined,
  agentsError: null,
  mismatch: { kind: 'none' },
  pagePullRequest: null,
}

/** The dock's actions; they never change, so reading them never re-renders. setExtras is useAssistantPageExtras's. */
export function useDockActions(): Omit<DockActions, 'setExtras'> {
  return useContext(DockActionsContext) ?? closedActions
}

/** What the user has of the dock: the assistant, their agents, both, or neither. */
export function useDockHalves(): DockHalves {
  return useContext(DockHalvesContext) ?? closedHalves
}

/** Whether the dock is open, which view it shows, and its other plain values. */
export function useDockFrame(): DockFrame {
  return useContext(DockFrameContext) ?? closedFrame
}

/** What the dock shows: its chats, agents and the shown item. Changes with each poll. */
export function useDockLists(): DockLists {
  return useContext(DockListsContext) ?? closedLists
}

/** Lets a page add what the URL alone does not say (the active saved search) to General's context. */
export function useAssistantPageExtras(extras: AssistantPageExtras): void {
  const setExtras = useContext(DockActionsContext)?.setExtras
  const savedSearchId = extras.savedSearchId
  useEffect(() => {
    if (!setExtras) return
    setExtras({ savedSearchId })
    return () => setExtras({})
  }, [setExtras, savedSearchId])
}
