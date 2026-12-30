import { createContext } from 'react'
import type { MyAgentSession } from '@/api/agentSessions'
import type { AssistantAgent, AssistantTab } from '@/api/assistantTypes'
import type { DockItem } from '@/utils/agentDock'
import type { BoxDraft } from '@/utils/boxDraft'
import type { ListRow } from '@/utils/assistantList'
import type { DockView, TabState } from '@/utils/assistantTabs'
import type { DockDisplay, DockHalves, PageMismatch } from '@/utils/dock'

export interface AssistantPageExtras {
  savedSearchId?: string | null
}

/** What a page that names no item in its path says it is about: the item, and the pull request it shows (null for a page with no pull request). */
export interface PageItemReport {
  item: DockItem
  pullRequest: number | null
}

/**
 * What such a page reports about itself: its item, or that it is still finding out (the pull request page while
 * its pull request loads), so the dock holds the route rather than pass through a page with no item.
 */
export type PageReport = PageItemReport | { pending: true }

export interface AssistantPrefill {
  text: string
  seq: number
}

/**
 * The dock's state, split by how often it changes so a component re-renders only for what it reads:
 * the actions never change, the halves change with the user and settings, the frame with a click, and
 * the lists with each poll.
 */

/** Every way to change the dock; stable for the provider's life. */
export interface DockActions {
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
  /** A way in naming an item's chat (?tab=assistant): the dock opens on the assistant view with the item's chat, as a Chats row's pick does; never creates a chat (a lookup reopens a closed one or shows a draft). With `agent` (?agent=<key>) it opens that agent's chat on the item; an agent with no open chat there opens the item's usual chat. */
  showChat: (item: DockItem, agent?: string) => void
  /** A selection naming an item (the graph): the dock shows it on the view it shows now and opens from `lg` up; never asks for, creates or reopens the item's chat. */
  showItem: (item: DockItem) => void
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
  /** The way back to the page's item: shows it as a visit to its page does (its open chat, else its chat asked for, or bare), on the view the dock shows now. Rejects when the lookup it starts fails, as pickRow does. */
  showPageItem: () => Promise<void>
  /** A chat tab or a `+` pick on the shown item: shows the chat side with that agent's open chat, else the Assistant's (asked for) or a draft, and remembers the choice on the item for the browser session. No-op with no item shown. Rejects when the lookup it starts fails, with the previous view restored. */
  chooseChat: (agent: string) => Promise<void>
  /** Closes chats, keeping their history (a tab's close, or a list row's close of every chat on its item); closes what it can and rejects with the first refusal. */
  closeChats: (ids: string[]) => Promise<void>
  /** The draft's first send created its conversation: show the real chat. */
  adoptDraft: (tab: AssistantTab) => void
  /** Sets what pages add to General's context; pages call it through useAssistantPageExtras. */
  setExtras: (e: AssistantPageExtras) => void
  /** Tells the dock which item a page that names none in its path is about (the pull request page), or that the page is still finding out; null clears it. Pages call it through useDockPageItem. */
  reportPageItem: (report: PageReport | null) => void
  retryTabs: () => void
  /** Opens the dock on General and types `text` into its box; never sends. */
  openWithPrefill: (text: string) => void
  /** The box took the prefill: drops it, unless a newer one replaced it. */
  clearPrefill: (seq: number) => void
  /** The kept reply draft for a Weaver agent session ID, its picked tags included; `EMPTY_DRAFT` when none. */
  getDraft: (sessionId: string) => BoxDraft
  /** Keeps (or, for an empty one, forgets) a reply draft until a reload. */
  saveDraft: (sessionId: string, draft: BoxDraft) => void
  /** Folds or unfolds the pin and saves dock_pin_folded. */
  setPinFolded: (folded: boolean) => void
  /** A close request for `sessionId` was accepted on `item`: the dock keeps the ask, until the close is seen to end or fail. Every close goes through useCloseAgents, which calls it. */
  noteAgentClose: (item: DockItem, sessionId: string) => void
  /** A close of `sessionId` on `item` was seen to end or fail, by whoever watched the item's session. */
  agentCloseSeen: (item: DockItem, sessionId: string, outcome: 'ended' | 'failed') => void
  /**
   * The pin ("Keep this chat while you browse"). On: the dock keeps what it shows through changes of page and stores it for the
   * tab; nothing to keep (the agent view with no item) leaves it off. Off: shows the page's item as `showPageItem` does, unless
   * the dock shows it already or the page has none. Rejects when that lookup fails, with the pin off.
   */
  setKeep: (on: boolean) => Promise<void>
}

/** The dock's frame: plain values that change only with the user's clicks and preferences. */
export interface DockFrame {
  open: boolean
  /** The view that shows (dockDisplay's view). */
  view: DockView
  /** The dock is on screen: AppShell mounts it only then (dockRendered). */
  rendered: boolean
  /** The saved width (or the old dock's, carried over); null for the default. */
  savedWidth: number | null
  /** Whether the list of chats and agents is open over the item view. */
  listOpen: boolean
  /** The pin over the assistant view is folded to one line: one preference for every item (dock_pin_folded). */
  pinFolded: boolean
  /** The assistant agents (the Assistant first, the rest by name); undefined until loaded (and never fetched while the dock is closed or has no assistant half). Changes rarely, so it is not a list. */
  assistantAgents: AssistantAgent[] | undefined
  /** The dock keeps its chat while the user browses: a change of page moves nothing (the pin). */
  keep: boolean
}

/** What the dock shows: the chat and agent lists and what follows from them; changes with each poll. */
export interface DockLists {
  /** Which view shows and what it shows (dockDisplay). */
  display: DockDisplay
  /** What pages add to General's context (the active saved search). */
  extras: AssistantPageExtras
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
  /** A request waiting to be typed into the message box; seq grows with each one. */
  prefill: AssistantPrefill | null
  /** The user's agents in the server's order; undefined until loaded, and while the dock is closed. */
  agents: MyAgentSession[] | undefined
  /** The agents list's load error, while it has no data. */
  agentsError: unknown
  /** How the shown item stands to the page: nothing to say, another item than the page's, or a page with no item. */
  mismatch: PageMismatch
  /** The pull request the top line names: the page's report, while the path names no item and the dock shows the reported item (shownPullRequest). */
  pagePullRequest: number | null
}

/** Provided by DockProvider; read through the hooks in hooks/useDock.ts. */
export const DockActionsContext = createContext<DockActions | null>(null)
/** What the user has: the assistant, their agents, both, or neither (dockHalves). */
export const DockHalvesContext = createContext<DockHalves | null>(null)
export const DockFrameContext = createContext<DockFrame | null>(null)
export const DockListsContext = createContext<DockLists | null>(null)
