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
import type { DockItem } from '@/utils/agentDock'
import { initialTabState } from '@/utils/assistantTabs'
import { EMPTY_DRAFT } from '@/utils/boxDraft'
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
  reportPageItem: () => {},
  retryTabs: () => {},
  openWithPrefill: () => {},
  clearPrefill: () => {},
  getDraft: () => EMPTY_DRAFT,
  saveDraft: () => {},
  setPinFolded: () => {},
  noteAgentClose: () => {},
  agentCloseSeen: () => {},
  setKeep: () => Promise.resolve(),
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
  keep: false,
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

/** The dock's actions; they never change, so reading them never re-renders. setExtras and reportPageItem are the page hooks'. */
export function useDockActions(): Omit<DockActions, 'setExtras' | 'reportPageItem'> {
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

/**
 * Tells the dock which item a page that names none in its path is about; cleared when the page unmounts or the
 * item changes. While `pending` (the page is still loading what names its item) it says so, and the dock holds
 * the item it had rather than treat the page as one with none.
 */
export function useDockPageItem(item: DockItem | null, pullRequest: number | null, pending = false): void {
  const reportPageItem = useContext(DockActionsContext)?.reportPageItem
  const namespace = item?.namespace
  const projectKey = item?.projectKey
  const itemNumber = item?.itemNumber
  useEffect(() => {
    if (!reportPageItem) return
    if (namespace !== undefined && projectKey !== undefined && itemNumber !== undefined) {
      reportPageItem({ item: { namespace, projectKey, itemNumber }, pullRequest })
    } else if (pending) {
      reportPageItem({ pending: true })
    } else return
    return () => reportPageItem(null)
  }, [reportPageItem, namespace, projectKey, itemNumber, pullRequest, pending])
}
