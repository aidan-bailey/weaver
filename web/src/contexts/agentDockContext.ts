import { createContext } from 'react'
import type { MyAgentSession } from '@/api/agentSessions'
import type { DockItem } from '@/utils/agentDock'

export interface AgentDockContextValue {
  /** Loom is on and the user isn't customer-only (dockAvailable). */
  available: boolean
  open: boolean
  /** Shows or hides the dock and saves agent_dock_open. */
  setOpen: (open: boolean) => void
  toggle: () => void
  /** The item the dock is on (resolveDockItem), null when there is none. */
  item: DockItem | null
  /** The user's agents in the server's order; undefined until loaded, and while the dock is closed. */
  mine: MyAgentSession[] | undefined
  /** The strip's load error, while it has no data. */
  mineError: unknown
  /** The kept reply draft for a Weaver agent session ID; '' when none. */
  getDraft: (sessionId: string) => string
  /** Keeps (or, for '', forgets) a reply draft until a reload. */
  saveDraft: (sessionId: string, text: string) => void
}

/** The Agents dock's state; provided by AgentDockProvider. */
export const AgentDockContext = createContext<AgentDockContextValue | null>(null)
