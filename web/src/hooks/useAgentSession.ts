import { useCallback, useEffect, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  answerAgentAsk,
  getAgentSession,
  getAgentTurns,
  getLoomStatus,
  listLoomWorkspaces,
  sendAgentReply,
  startAgentSession,
} from '@/api/agentSessions'
import type { StartAgentInput } from '@/api/agentSessions'
import type { AnswerBody } from '@/api/loomTypes'
import { usePublicSettings } from '@/hooks/useSystemSettings'
import { AGENT_POLL_OPEN_MS, agentPollMs } from '@/utils/agentSession'
import { mergeTurns, turnsQuery, type HeldTurns, type TurnsLoad } from '@/utils/loomTurns'

const agentSessionKey = (projectKey: string, itemNumber: number) =>
  ['projects', projectKey, 'items', itemNumber, 'agent-session']

/** Whether the loom integration is on, and loom's web URL ('' when unset). */
export function useLoomSettings(): { enabled: boolean; webUrl: string } {
  const { data } = usePublicSettings()
  return {
    enabled: data?.loom_enabled === true,
    webUrl: typeof data?.loom_web_url === 'string' ? data.loom_web_url : '',
  }
}

/** The item's agent session; polled fast while the Agent tab is open, slowly otherwise. */
export function useAgentSession(projectKey: string, itemNumber: number, opts: { enabled: boolean; tabOpen: boolean }) {
  return useQuery({
    queryKey: agentSessionKey(projectKey, itemNumber),
    queryFn: () => getAgentSession(projectKey, itemNumber),
    enabled: opts.enabled && !!projectKey && itemNumber > 0,
    refetchInterval: (query) => agentPollMs(query.state.data, opts.tabOpen),
  })
}

export function useStartAgentSession(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (input: StartAgentInput) => startAgentSession(projectKey, itemNumber, input),
    onSettled: () => qc.invalidateQueries({ queryKey: agentSessionKey(projectKey, itemNumber) }),
  })
}

export function useSendAgentReply(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (text: string) => sendAgentReply(projectKey, itemNumber, text),
    onSettled: () => qc.invalidateQueries({ queryKey: agentSessionKey(projectKey, itemNumber) }),
  })
}

export function useAnswerAgentAsk(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ ask, body }: { ask: string; body: AnswerBody }) => answerAgentAsk(projectKey, itemNumber, ask, body),
    // Refetch on error too: a closed ask (agent_session_ask_closed) leaves the session's asks.
    onSettled: () => qc.invalidateQueries({ queryKey: agentSessionKey(projectKey, itemNumber) }),
  })
}

export function useLoomWorkspaces(slug: string, enabled: boolean) {
  return useQuery({
    queryKey: ['namespaces', slug, 'loom', 'workspaces'],
    queryFn: () => listLoomWorkspaces(slug),
    enabled: enabled && !!slug,
    retry: false,
  })
}

export function useLoomStatus() {
  return useQuery({ queryKey: ['admin', 'loom'], queryFn: getLoomStatus, retry: false })
}

export interface AgentTurns {
  held: HeldTurns | undefined
  /** The kind of load whose page produced `held`. */
  landed: TurnsLoad | undefined
  /** The last read's error, null when it succeeded; held pages stay. */
  error: unknown
  load: (kind: TurnsLoad) => void
}

/**
 * useAgentTurns holds the session's conversation pages: the newest on mount, earlier pages on
 * request, and a refresh every 5 s while `live`. One read is in flight at a time. Mount it under a
 * `key` of the loom session ID, so a new session starts from nothing.
 */
export function useAgentTurns(projectKey: string, itemNumber: number, live: boolean): AgentTurns {
  const [state, setState] = useState<{ held?: HeldTurns; landed?: TurnsLoad; error: unknown }>({ error: null })
  const heldRef = useRef<HeldTurns | undefined>(undefined)
  const inFlight = useRef(false)

  const load = useCallback(
    (kind: TurnsLoad) => {
      if (inFlight.current) return
      const held = heldRef.current
      if (kind === 'earlier' && (held === undefined || held.earlier === null)) return
      const { kind: k, query } = turnsQuery(held, kind)
      inFlight.current = true
      getAgentTurns(projectKey, itemNumber, query)
        .then((page) => {
          const next = mergeTurns(heldRef.current, page, k)
          heldRef.current = next
          setState({ held: next, landed: page.reset ? 'newest' : k, error: null })
        })
        .catch((error: unknown) => setState((s) => ({ ...s, error })))
        .finally(() => {
          inFlight.current = false
        })
    },
    [projectKey, itemNumber],
  )

  useEffect(() => {
    load('newest')
  }, [load])

  useEffect(() => {
    if (!live) return
    const id = setInterval(() => load('refresh'), AGENT_POLL_OPEN_MS)
    return () => clearInterval(id)
  }, [live, load])

  return { held: state.held, landed: state.landed, error: state.error, load }
}
