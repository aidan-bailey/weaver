import { useContext } from 'react'
import { AgentDockContext, type AgentDockContextValue } from '@/contexts/agentDockContext'

const closed: AgentDockContextValue = {
  available: false,
  open: false,
  setOpen: () => {},
  toggle: () => {},
  item: null,
  mine: undefined,
  mineError: null,
  getDraft: () => '',
  saveDraft: () => {},
}

/** The Agents dock's state; closed and unavailable outside an AgentDockProvider. */
export function useAgentDock(): AgentDockContextValue {
  return useContext(AgentDockContext) ?? closed
}
