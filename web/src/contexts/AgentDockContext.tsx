import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useLocation } from 'react-router-dom'
import { useAuth } from '@/contexts/AuthContext'
import { useAssistantPanel } from '@/hooks/useAssistantPanel'
import { useLoomSettings, useMyAgentSessions } from '@/hooks/useAgentSession'
import { usePreference, useSetPreference } from '@/hooks/usePreferences'
import {
  AGENT_DOCK_OPEN_PREF,
  dockAvailable,
  resolveDockItem,
  resolveDocks,
  sameDockItem,
  type DockItem,
  type DockOpen,
} from '@/utils/agentDock'
import { dockRouteItem } from '@/utils/agentWorkspace'
import { AgentDockContext, type AgentDockContextValue } from './agentDockContext'

/**
 * Holds the Agents dock's open state, the one-dock-at-a-time rule with the assistant, which
 * item the dock is on, the user's agents for the strip and the reply drafts. Mounted inside
 * AssistantProvider so it can read and close the assistant.
 */
export function AgentDockProvider({ children }: { children: ReactNode }) {
  const { user } = useAuth()
  const { enabled: loomEnabled } = useLoomSettings()
  const available = dockAvailable(loomEnabled, user)
  const location = useLocation()
  const assistant = useAssistantPanel()

  const { data: openPref } = usePreference<boolean>(AGENT_DOCK_OPEN_PREF)
  const { mutate: savePref } = useSetPreference()
  const [openLocal, setOpenLocal] = useState<boolean | null>(null)
  const open = available && (openLocal ?? openPref === true)

  const setOpen = useCallback(
    (v: boolean) => {
      setOpenLocal(v)
      savePref({ key: AGENT_DOCK_OPEN_PREF, value: v })
    },
    [savePref],
  )
  const toggle = useCallback(() => setOpen(!open), [open, setOpen])

  // Only one dock shows at a time: when both end up open, the one that was already open stays.
  // A layout effect, so the closed dock never paints.
  const assistantOpen = assistant.open
  const assistantSetOpen = assistant.setOpen
  const prevOpen = useRef<DockOpen | null>(null)
  useLayoutEffect(() => {
    const next: DockOpen = { agents: open, assistant: assistantOpen }
    const close = resolveDocks(prevOpen.current, next)
    prevOpen.current = next
    if (close === 'assistant') assistantSetOpen(false)
    else if (close === 'agents') setOpen(false)
  }, [open, assistantOpen, assistantSetOpen, setOpen])

  const query = useMyAgentSessions(available && open)
  const mine = available && open ? query.data : undefined
  const mineError = query.data ? null : query.error

  // The item the dock is on: the route's, else the last one shown, else the strip's first row.
  const route = useMemo(() => dockRouteItem(location.pathname), [location.pathname])
  const [last, setLast] = useState<DockItem | null>(null)
  const item = resolveDockItem(route, last, mine)
  useEffect(() => {
    if (item && !sameDockItem(item, last)) setLast(item)
  }, [item, last])

  // Reply drafts live until a reload; a ref, so typing never re-renders the provider.
  const drafts = useRef(new Map<string, string>())
  const getDraft = useCallback((sessionId: string) => drafts.current.get(sessionId) ?? '', [])
  const saveDraft = useCallback((sessionId: string, text: string) => {
    if (text === '') drafts.current.delete(sessionId)
    else drafts.current.set(sessionId, text)
  }, [])

  const value = useMemo<AgentDockContextValue>(
    () => ({ available, open, setOpen, toggle, item, mine, mineError, getDraft, saveDraft }),
    [available, open, setOpen, toggle, item, mine, mineError, getDraft, saveDraft],
  )
  return <AgentDockContext.Provider value={value}>{children}</AgentDockContext.Provider>
}
