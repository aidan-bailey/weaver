import { createContext } from 'react'
import type { AssistantItemRef, AssistantTab } from '@/api/assistantTypes'
import type { TabState } from '@/utils/assistantTabs'

export interface AssistantPageExtras {
  savedSearchId?: string | null
}

export interface AssistantPrefill {
  text: string
  seq: number
}

export interface AssistantContextValue {
  open: boolean
  setOpen: (v: boolean) => void
  toggle: () => void
  available: boolean
  extras: AssistantPageExtras
  setExtras: (e: AssistantPageExtras) => void
  /** The caller's open chats (General and one per work item). */
  tabs: AssistantTab[]
  tabState: TabState
  /** Activates a tab by conversation id; null = General. */
  selectTab: (id: string | null) => void
  /**
   * Shows a row of the list without navigating: its open chat (`chatId`), else asks for the
   * item's chat, which reopens a closed one or makes a draft. Rejects when the lookup fails.
   */
  pickItem: (item: AssistantItemRef, chatId: string | null) => Promise<void>
  /** Whether the panel's list of chats and agents is open over the chat. */
  listOpen: boolean
  setListOpen: (v: boolean) => void
  /** Ctrl+/: opens the panel on its list, or closes the list when it shows. */
  toggleList: () => void
  /** Closes an item chat's tab; rejects when the API refuses. */
  closeTab: (id: string) => Promise<void>
  /** The draft's first send created its conversation: show the real tab. */
  adoptDraft: (tab: AssistantTab) => void
  /** Chats whose reply finished while another tab was shown. */
  unread: ReadonlySet<string>
  /** The General chat's conversation id: the list's entry, or the signed-in user's id (the same value) before it loads. */
  generalId: string | null
  /** The tab list's load error, while it has no data to show. */
  tabsError: unknown
  /** Refetches the tab list. */
  retryTabs: () => void
  /** A request waiting to be typed into the message box; seq grows with each one. */
  prefill: AssistantPrefill | null
  /** Opens the panel on General and types `text` into its box; never sends. */
  openWithPrefill: (text: string) => void
  /** The box took the prefill: drops it, unless a newer one replaced it. */
  clearPrefill: (seq: number) => void
}

/** The assistant panel's state; provided by AssistantProvider. */
export const AssistantContext = createContext<AssistantContextValue | null>(null)
