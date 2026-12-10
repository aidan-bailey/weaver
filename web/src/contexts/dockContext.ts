import { createContext } from 'react'
import type { MyAgentSession } from '@/api/agentSessions'
import type { AssistantTab } from '@/api/assistantTypes'
import type { DockItem } from '@/utils/agentDock'
import type { ListRow } from '@/utils/assistantList'
import type { DockView, TabState } from '@/utils/assistantTabs'
import type { DockDisplay, DockHalves } from '@/utils/dock'

export interface AssistantPageExtras {
  savedSearchId?: string | null
}

export interface AssistantPrefill {
  text: string
  seq: number
}

export interface DockContextValue {
  /** What the user has: the assistant, their agents, both, or neither (dockHalves). */
  halves: DockHalves
  open: boolean
  /** Which view shows and what it shows (dockDisplay). */
  display: DockDisplay
  /** The dock is on screen: AppShell mounts it only then (dockRendered). */
  rendered: boolean
  /** The saved width (or the old dock's, carried over); null for the default. */
  savedWidth: number | null
  /** Shows or hides the dock and saves dock_open. */
  setOpen: (open: boolean) => void
  /** ✦ and Ctrl+.: closes the dock while it shows the assistant view, else opens it there. */
  toggleAssistant: () => void
  /** The agent button and Ctrl+;: closes the dock while it shows the agent view, else opens it there. */
  toggleAgents: () => void
  /** The switch: shows `view` and keeps it across items (dock_view). */
  chooseView: (view: DockView) => void
  /** A way in naming an item's agent (?tab=agent, the header's badge, Start agent): the dock opens on its agent view; null keeps the item shown. */
  showAgent: (item: DockItem | null) => void
  /** A selection naming an item (the graph): the dock shows it on the view it shows now and opens from `lg` up; never asks for, creates or reopens the item's chat. */
  showItem: (item: DockItem) => void
  /** Whether the list of chats and agents is open over the item view. */
  listOpen: boolean
  setListOpen: (open: boolean) => void
  /** Ctrl+/: opens the dock on its list, or closes the list when it shows. */
  toggleList: () => void
  /** Picks General from the list: the assistant view, whatever the kept view. */
  pickGeneral: () => void
  /**
   * Picks a row without navigating. A Chats row shows the assistant view; an agent's row shows the
   * kept view, and on the assistant view asks for the item's chat. Rejects when that lookup fails.
   */
  pickRow: (row: ListRow) => Promise<void>
  /** Closes an item's chat, keeping its history; rejects when the API refuses. */
  closeChat: (id: string) => Promise<void>
  /** The draft's first send created its conversation: show the real chat. */
  adoptDraft: (tab: AssistantTab) => void
  /** What pages add to General's context (the active saved search). */
  extras: AssistantPageExtras
  setExtras: (e: AssistantPageExtras) => void
  /** The caller's open chats (General and one per work item). */
  tabs: AssistantTab[]
  /** Which item the dock shows, and how its chat stands. */
  tabState: TabState
  /** Chats whose reply finished while another was shown. */
  unread: ReadonlySet<string>
  /** The General chat's conversation id: the list's entry, or the signed-in user's id (the same value) before it loads. */
  generalId: string | null
  /** The chat list's load error, while it has no data to show. */
  tabsError: unknown
  retryTabs: () => void
  /** A request waiting to be typed into the message box; seq grows with each one. */
  prefill: AssistantPrefill | null
  /** Opens the dock on General and types `text` into its box; never sends. */
  openWithPrefill: (text: string) => void
  /** The box took the prefill: drops it, unless a newer one replaced it. */
  clearPrefill: (seq: number) => void
  /** The user's agents in the server's order; undefined until loaded, and while the dock is closed. */
  agents: MyAgentSession[] | undefined
  /** The agents list's load error, while it has no data. */
  agentsError: unknown
  /** The kept reply draft for a Weaver agent session ID; '' when none. */
  getDraft: (sessionId: string) => string
  /** Keeps (or, for '', forgets) a reply draft until a reload. */
  saveDraft: (sessionId: string, text: string) => void
  /** The pin over the assistant view is folded to one line: one preference for every item (dock_pin_folded). */
  pinFolded: boolean
  /** Folds or unfolds the pin and saves dock_pin_folded. */
  setPinFolded: (folded: boolean) => void
}

/** The dock's state; provided by DockProvider. */
export const DockContext = createContext<DockContextValue | null>(null)
