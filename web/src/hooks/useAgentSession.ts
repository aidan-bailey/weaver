import { useCallback, useEffect, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import {
  answerAgentAsk,
  closeAgentSession,
  copyAgentNow,
  getAgentDiff,
  getAgentDocument,
  getAgentJobLog,
  getAgentLaunchOptions,
  getAgentMockup,
  getAgentSession,
  getAgentTurns,
  getArchivedChat,
  getLoomStatus,
  getStoredAgentDocument,
  listActiveAgentSessions,
  listAgentArchives,
  listAgentDocuments,
  listLoomWorkspaces,
  listMyAgentSessions,
  listNeedsYou,
  listProjectAgentSessions,
  sendAgentReply,
  skipAgentWrapUp,
  startAgentSession,
} from '@/api/agentSessions'
import type { AgentSession, AgentSessionView, CloseOptions, StartAgentInput } from '@/api/agentSessions'
import type { AnswerBody } from '@/api/loomTypes'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useAgentLiveState } from '@/hooks/agentLiveStore'
import { useDockActions } from '@/hooks/useDock'
import { usePublicSettings } from '@/hooks/useSystemSettings'
import {
  AGENT_POLL_IDLE_MS,
  AGENT_POLL_OPEN_MS,
  agentPollMs,
  agentSessionQueryKey,
  agentStreamCovers,
  agentStreamPollMs,
  turnsPollOn,
  sessionsByItem,
} from '@/utils/agentSession'
import { agentDiffQueryKey } from '@/utils/agentChanges'
import { paneNamespace } from '@/utils/agentDock'
import { agentDocumentQueryKey, sameDocumentKey, storedDocumentQueryKey, type SessionDocument } from '@/utils/agentDocuments'
import { isClientError } from '@/utils/apiError'
import { agentJobLogQueryKey, appendLog, logAfter, logInterval, logStopped, readAgain, type HeldLog } from '@/utils/agentJobs'
import { agentMockupQueryKey } from '@/utils/agentMockup'
import { needsYouBadge } from '@/utils/needsYou'
import { createLoadGate } from '@/utils/agentLive'
import { mergeTurns, turnsQuery, type HeldTurns, type TurnsLoad } from '@/utils/loomTurns'

/** Whether the loom integration is on, and loom's web URL ('' when unset). */
export function useLoomSettings(): { enabled: boolean; webUrl: string } {
  const { data } = usePublicSettings()
  return {
    enabled: data?.loom_enabled === true,
    webUrl: typeof data?.loom_web_url === 'string' ? data.loom_web_url : '',
  }
}

/**
 * The item's agent session; polled fast while the Agents dock shows it (`tabOpen`), slowly otherwise, or
 * every `refetchMs` when set. While the item's live stream is connected (see `useAgentLiveStream`) and
 * the stream sees every change to the view (`agentStreamCovers`), the poll slows to the idle rate,
 * since the stream refetches the view on each change.
 */
export function useAgentSession(
  projectKey: string,
  itemNumber: number,
  opts: { enabled: boolean; tabOpen: boolean; namespace?: string; refetchMs?: number },
) {
  const { live } = useAgentLiveState(projectKey, itemNumber, opts.namespace)
  return useQuery({
    queryKey: agentSessionQueryKey(projectKey, itemNumber, opts.namespace),
    queryFn: () => getAgentSession(projectKey, itemNumber, opts.namespace),
    enabled: opts.enabled && !!projectKey && itemNumber > 0,
    refetchInterval: (query) =>
      agentStreamPollMs(opts.refetchMs ?? agentPollMs(query.state.data, opts.tabOpen), live && agentStreamCovers(query.state.data)),
  })
}

/**
 * The project's agent sessions by work item ID, for the List and Board views; empty while loom is
 * off. Polled at the worker's sync interval, since the rows change only when it reads loom.
 */
export function useProjectAgentSessions(projectKey: string): ReadonlyMap<string, AgentSession> {
  const { enabled } = useLoomSettings()
  const { data } = useQuery({
    queryKey: ['projects', projectKey, 'agent-sessions'],
    queryFn: () => listProjectAgentSessions(projectKey),
    enabled: enabled && !!projectKey,
    refetchInterval: AGENT_POLL_IDLE_MS,
    select: sessionsByItem,
  })
  return data ?? EMPTY_SESSIONS
}

const EMPTY_SESSIONS: ReadonlyMap<string, AgentSession> = new Map()

/**
 * The project's active agent sessions, for the Agents page; off while loom is. Polled at the
 * worker's sync interval. The key sits under the List/Board one, so starting an agent (which
 * invalidates `['projects', key, 'agent-sessions']`) refreshes it too.
 */
export function useActiveAgentSessions(projectKey: string) {
  const { enabled } = useLoomSettings()
  return useQuery({
    queryKey: ['projects', projectKey, 'agent-sessions', 'active'],
    queryFn: () => listActiveAgentSessions(projectKey),
    enabled: enabled && !!projectKey,
    refetchInterval: AGENT_POLL_IDLE_MS,
  })
}

export const NEEDS_YOU_KEY = ['user', 'agent-sessions', 'needs-you']

/**
 * The agent sessions waiting on the user across their projects, for the Feed; off while loom is.
 * Polled at the worker's sync interval.
 */
export function useNeedsYou() {
  const { enabled } = useLoomSettings()
  return useQuery({
    queryKey: NEEDS_YOU_KEY,
    queryFn: listNeedsYou,
    enabled,
    refetchInterval: AGENT_POLL_IDLE_MS,
  })
}

export const MY_AGENTS_KEY = ['user', 'agent-sessions', 'mine']

/**
 * The user's active agent sessions across their projects, for the Agents dock. The caller folds
 * the loom check into `enabled`. Polled at the worker's sync interval.
 */
export function useMyAgentSessions(enabled: boolean) {
  return useQuery({
    queryKey: MY_AGENTS_KEY,
    queryFn: listMyAgentSessions,
    enabled,
    refetchInterval: AGENT_POLL_IDLE_MS,
  })
}

/** The number of agents that need an answer, for the sidebar badge and the top bar (undefined when none; finished agents do not count); shares useNeedsYou's cache entry. */
export function useNeedsYouCount(): number | undefined {
  const { enabled } = useLoomSettings()
  const { data } = useQuery({
    queryKey: NEEDS_YOU_KEY,
    queryFn: listNeedsYou,
    enabled,
    refetchInterval: AGENT_POLL_IDLE_MS,
    select: needsYouBadge,
  })
  return data
}

/**
 * useAgentLaunchOptions reads what the Start dialog offers, per repository: loom's accounts with their usage, and
 * its model and effort choices with their defaults.
 * A failure is final (no retry): the dialog then hides the three pickers and loom uses the workspace's account,
 * model and effort settings.
 * With `resolve` and no repository, it asks the API which repository a start would run in (the home repository).
 */
export function useAgentLaunchOptions(projectKey: string, itemNumber: number, repoId: string, namespace?: string, resolve = false) {
  return useQuery({
    queryKey: [...agentSessionQueryKey(projectKey, itemNumber, namespace), 'launch-options', repoId],
    queryFn: () => getAgentLaunchOptions(projectKey, itemNumber, repoId, namespace),
    enabled: repoId !== '' || resolve,
    retry: false,
  })
}

export function useStartAgentSession(projectKey: string, itemNumber: number, namespace?: string) {
  const invalidate = useInvalidateAgentSession(projectKey, itemNumber, namespace)
  return useMutation({
    mutationFn: (input: StartAgentInput) => startAgentSession(projectKey, itemNumber, input, namespace),
    onSettled: invalidate,
  })
}

/** Invalidates what a start or a close request changes: the session view, the project's and the global Agents tables' rows, the Feed and the Agents dock. */
function invalidateAgentSession(qc: QueryClient, projectKey: string, itemNumber: number, namespace?: string) {
  return Promise.all([
    qc.invalidateQueries({ queryKey: agentSessionQueryKey(projectKey, itemNumber, namespace) }),
    qc.invalidateQueries({ queryKey: ['projects', projectKey, 'agent-sessions'] }),
    qc.invalidateQueries({ queryKey: ['global', 'agent-sessions'] }),
    qc.invalidateQueries({ queryKey: NEEDS_YOU_KEY }),
    qc.invalidateQueries({ queryKey: MY_AGENTS_KEY }),
  ])
}

function useInvalidateAgentSession(projectKey: string, itemNumber: number, namespace?: string) {
  const qc = useQueryClient()
  return () => invalidateAgentSession(qc, projectKey, itemNumber, namespace)
}

/** The item a close request is for: `namespace` is its real slug (never the pane form, where undefined means the active namespace). */
export interface CloseTarget {
  projectKey: string
  itemNumber: number
  namespace: string
}

/**
 * The one way a close request is sent: every control that closes a session goes through this function, so what
 * follows a close is written once. It posts the close (through `paneNamespace`, so the request and the cache
 * keys are the item's page's), refetches what a close changes whether it succeeded or failed, and on success
 * tells the dock which session the user asked to close (`noteAgentClose`). The function is stable.
 */
export function useCloseAgents(): (target: CloseTarget, opts?: CloseOptions) => Promise<AgentSessionView> {
  const qc = useQueryClient()
  const { activeNamespace } = useNamespaceContext()
  const { noteAgentClose } = useDockActions()
  const active = activeNamespace?.slug
  return useCallback(
    async (target, opts) => {
      const ns = paneNamespace(target.namespace, active)
      try {
        const view = await closeAgentSession(target.projectKey, target.itemNumber, ns, opts)
        if (view.session) noteAgentClose(target, view.session.id)
        return view
      } finally {
        await invalidateAgentSession(qc, target.projectKey, target.itemNumber, ns)
      }
    },
    [qc, active, noteAgentClose],
  )
}

/**
 * Closes the item's session; also the retry of a failed close. `namespace` is the pane form: undefined means the
 * active namespace's item. The mutation takes the close's options, or none.
 */
export function useCloseAgentSession(projectKey: string, itemNumber: number, namespace?: string) {
  const { activeNamespace } = useNamespaceContext()
  const closeAgents = useCloseAgents()
  const real = namespace ?? activeNamespace?.slug ?? 'default'
  return useMutation({
    mutationFn: (opts: CloseOptions | void) => closeAgents({ projectKey, itemNumber, namespace: real }, opts || undefined),
  })
}

/** Skips the wait for loom jobs in a close. */
export function useCopyAgentNow(projectKey: string, itemNumber: number, namespace?: string) {
  const invalidate = useInvalidateAgentSession(projectKey, itemNumber, namespace)
  return useMutation({
    mutationFn: () => copyAgentNow(projectKey, itemNumber, namespace),
    onSettled: invalidate,
  })
}

/** Skips the wait for the agent's wrap-up in a close. */
export function useSkipAgentWrapUp(projectKey: string, itemNumber: number, namespace?: string) {
  const invalidate = useInvalidateAgentSession(projectKey, itemNumber, namespace)
  return useMutation({
    mutationFn: () => skipAgentWrapUp(projectKey, itemNumber, namespace),
    onSettled: invalidate,
  })
}

/**
 * The item's archived sessions. `endedAt` (the view's session's ended_at) is part of the key, so a
 * close that finishes while the tab is open refetches the list: the new archive appears.
 */
export function useAgentArchives(
  projectKey: string,
  itemNumber: number,
  enabled: boolean,
  endedAt?: string | null,
  namespace?: string,
) {
  return useQuery({
    queryKey: [...agentSessionQueryKey(projectKey, itemNumber, namespace), 'archives', endedAt ?? null],
    queryFn: () => listAgentArchives(projectKey, itemNumber, namespace),
    enabled: enabled && !!projectKey && itemNumber > 0,
  })
}

/** One archived chat's turns; an archive never changes, so it is never refetched. */
export function useArchivedChat(
  projectKey: string,
  itemNumber: number,
  sessionId: string,
  chatId: string,
  namespace?: string,
) {
  return useQuery({
    queryKey: [...agentSessionQueryKey(projectKey, itemNumber, namespace), 'archives', sessionId, 'chats', chatId],
    queryFn: () => getArchivedChat(projectKey, itemNumber, sessionId, chatId, namespace),
    enabled: !!sessionId && !!chatId,
    staleTime: Infinity,
  })
}

/**
 * The session's companion page for the screen `screen` stamped `changed`. Both are in the key, so a rewritten screen
 * reads again and nothing else does: no polling, no refetch on focus or reconnect, no retry. Only the reload
 * button's `refetch` reads it again. It has no `enabled` flag: it runs while its component is mounted, and the
 * component mounts only while a frame shows.
 */
export function useAgentMockup(projectKey: string, itemNumber: number, opts: { screen: string; changed: string; namespace?: string }) {
  return useQuery({
    queryKey: agentMockupQueryKey(projectKey, itemNumber, opts.screen, opts.changed, opts.namespace),
    queryFn: () => getAgentMockup(projectKey, itemNumber, opts.namespace),
    staleTime: Infinity,
    retry: false,
    refetchInterval: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
}

/**
 * One of the live session's documents. Its path and change stamp are in the key, so a rewritten document is a new
 * entry and nothing else reads again: no polling, no refetch on focus or reconnect, no retry. Like the mockup it has
 * no `enabled` flag; it runs while its component is mounted. A rewrite keeps the previous copy of the same
 * document (same kind and path) on screen while the new one loads, and never another document's.
 */
export function useAgentDocument(projectKey: string, itemNumber: number, doc: SessionDocument, namespace?: string) {
  const key = agentDocumentQueryKey(projectKey, itemNumber, doc, namespace)
  return useQuery({
    queryKey: key,
    queryFn: () => getAgentDocument(projectKey, itemNumber, doc.flowPlan, doc.doc, namespace),
    placeholderData: (prev, prevQuery) => (sameDocumentKey(prevQuery?.queryKey, key) ? prev : undefined),
    staleTime: Infinity,
    retry: false,
    refetchInterval: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
}

/**
 * The item's stored documents, by session. Polled slowly while `open` and a session of the list is still live, so a
 * copy taken as the session works shows up; a list of ended sessions never changes, so it is not polled.
 */
export function useAgentDocuments(
  projectKey: string,
  itemNumber: number,
  opts: { enabled: boolean; open: boolean; namespace?: string },
) {
  return useQuery({
    queryKey: [...agentSessionQueryKey(projectKey, itemNumber, opts.namespace), 'documents'],
    queryFn: () => listAgentDocuments(projectKey, itemNumber, opts.namespace),
    enabled: opts.enabled && !!projectKey && itemNumber > 0,
    refetchInterval: (query) =>
      opts.open && (query.state.data ?? []).some((s) => s.session.ended_at === null) ? AGENT_POLL_IDLE_MS : false,
  })
}

/**
 * One stored document. A stored copy is only ever replaced, so the key holds its `updated_at` and it is never stale;
 * a replaced copy keeps the previous one of the same document on screen while it loads. A 4xx (a 404
 * `agent_document_not_found`) is final and is not retried.
 */
export function useStoredAgentDocument(
  projectKey: string,
  itemNumber: number,
  doc: { id: string; updated_at: string } | null,
  namespace?: string,
) {
  const key = storedDocumentQueryKey(doc?.id ?? '', doc?.updated_at ?? '', namespace)
  return useQuery({
    queryKey: key,
    queryFn: () => getStoredAgentDocument(projectKey, itemNumber, doc?.id ?? '', namespace),
    enabled: doc !== null,
    placeholderData: (prev, prevQuery) => (sameDocumentKey(prevQuery?.queryKey, key) ? prev : undefined),
    retry: (count, err) => !isClientError(err) && count < 3,
    staleTime: Infinity,
  })
}

/**
 * The session's diff against its base commit. It has no `enabled` flag: it reads while its component is mounted, and
 * the component mounts only while the Changes tab shows. Its key sits outside `projects` and the session view's key,
 * so the broad invalidations under those never refetch a large diff; only the component's `refetch` (a changed
 * count, a stopped session, the reload button) reads it again, and a mount always does.
 */
export function useAgentDiff(projectKey: string, itemNumber: number, namespace?: string) {
  return useQuery({
    queryKey: agentDiffQueryKey(projectKey, itemNumber, namespace),
    queryFn: () => getAgentDiff(projectKey, itemNumber, namespace),
    staleTime: Infinity,
    retry: false,
    refetchInterval: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    refetchOnMount: 'always',
  })
}

/**
 * One job's log, held and followed: each read asks `after` the held end and appends the page (see `appendLog`), so the
 * query's data is the whole held log. While `live` it reads every 2 s. A read is at most 64 KiB, so after a full page it
 * reads again at once, live or not, and after 8 full pages in a row the next read takes the tail in place of the held log
 * (see `logAfter`); once the job isn't live it drains, reading again at once while each read brings new text. The key
 * sits outside `projects` and the session view's key, so a send or an answer never re-reads a log; it never retries, and
 * does not read on focus or reconnect. A mount reads again, after the held end while the log is still cached. Mount it
 * under a `key` of the job.
 */
export function useAgentJobLog(projectKey: string, itemNumber: number, job: number, live: boolean, namespace?: string) {
  const qc = useQueryClient()
  const key = agentJobLogQueryKey(projectKey, itemNumber, job, namespace)
  const query = useQuery<HeldLog>({
    queryKey: key,
    queryFn: async () => {
      const held = qc.getQueryData<HeldLog>(key)
      return appendLog(held, await getAgentJobLog(projectKey, itemNumber, job, logAfter(held), namespace))
    },
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    refetchOnMount: 'always',
    refetchInterval: (q) => logInterval(live, q.state.error),
  })
  const { refetch, error, data } = query
  const stopped = logStopped(error)

  // A job that stops being live is read again at once (its last output), unless the log is stopped.
  const wasLive = useRef(live)
  useEffect(() => {
    const was = wasLive.current
    wasLive.current = live
    if (was && !live && !stopped) void refetch()
  }, [live, stopped, refetch])

  // Catch-up and drain: a read that moves the held end is followed at once by another after a full page (live or not),
  // and after any such read once the job isn't live; a read that moves nothing (or fails) is the last. This also reads
  // on to the end of a finished job opened with a stale cached log.
  const seen = useRef(data)
  useEffect(() => {
    const before = seen.current
    seen.current = data
    if (readAgain(before, data, live)) void refetch()
  }, [data, live, refetch])

  return { log: data, error }
}

export function useSendAgentReply(projectKey: string, itemNumber: number, namespace?: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (text: string) => sendAgentReply(projectKey, itemNumber, text, null, namespace),
    onSettled: () => qc.invalidateQueries({ queryKey: agentSessionQueryKey(projectKey, itemNumber, namespace) }),
  })
}

export function useAnswerAgentAsk(projectKey: string, itemNumber: number, namespace?: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ ask, body }: { ask: string; body: AnswerBody }) =>
      answerAgentAsk(projectKey, itemNumber, ask, body, namespace),
    // Refetch on error too: a closed ask (agent_session_ask_closed) leaves the session's asks.
    onSettled: () => qc.invalidateQueries({ queryKey: agentSessionQueryKey(projectKey, itemNumber, namespace) }),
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
  /**
   * `Date.now()` when the last read of the newest turns that landed began, 0 before the first: a turn that existed
   * by then is in `held`. A read of an earlier page leaves it.
   */
  readAt: number
  /** The last read's error, null when it succeeded; held pages stay. */
  error: unknown
  load: (kind: TurnsLoad) => void
}

/**
 * useAgentTurns holds the session's conversation pages: the newest on mount, earlier pages on
 * request, and a refresh every 5 s while `live`, or while no turn is held, whatever the stored status says (every
 * 30 s while the item's stream is open, which also refreshes on each transcript signal). One read is in flight at a time, and a signal's refresh that
 * arrives mid-read runs when it ends. Mount it under a `key` of the loom session ID, so a new session
 * starts from nothing.
 */
export function useAgentTurns(projectKey: string, itemNumber: number, live: boolean, namespace?: string): AgentTurns {
  const [state, setState] = useState<{ held?: HeldTurns; landed?: TurnsLoad; readAt: number; error: unknown }>({
    readAt: 0,
    error: null,
  })
  const heldRef = useRef<HeldTurns | undefined>(undefined)
  const gate = useRef(createLoadGate())
  const { live: streamLive, turns } = useAgentLiveState(projectKey, itemNumber, namespace)

  const load = useCallback(
    (kind: TurnsLoad): void => {
      if (kind === 'earlier' && (heldRef.current === undefined || heldRef.current.earlier === null)) return
      if (!gate.current.begin(kind === 'refresh')) return
      void (async () => {
        let next: TurnsLoad = kind
        for (;;) {
          let owed = false
          try {
            const { kind: k, query } = turnsQuery(heldRef.current, next)
            const began = Date.now()
            const page = await getAgentTurns(projectKey, itemNumber, query, namespace)
            const merged = mergeTurns(heldRef.current, page, k)
            heldRef.current = merged
            const landed = page.reset ? 'newest' : k
            setState((s) => ({ held: merged, landed, readAt: landed === 'earlier' ? s.readAt : began, error: null }))
          } catch (error: unknown) {
            setState((s) => ({ ...s, error }))
          } finally {
            // Always end the load: a skipped end leaves the gate in flight and drops every later load.
            owed = gate.current.end()
          }
          // A signal arrived mid-read, which may have read before the change: read again.
          if (!owed || !gate.current.begin(true)) return
          next = 'refresh'
        }
      })()
    },
    [projectKey, itemNumber, namespace],
  )

  useEffect(() => {
    load('newest')
  }, [load])

  // A boolean, so the timer restarts when polling turns on or off and not at every page that lands.
  const polling = turnsPollOn(live, state.held)
  useEffect(() => {
    if (!polling) return
    const ms = agentStreamPollMs(AGENT_POLL_OPEN_MS, streamLive)
    if (ms === false) return
    const id = setInterval(() => load('refresh'), ms)
    return () => clearInterval(id)
  }, [polling, streamLive, load])

  // A transcript signal from the stream refreshes the pages, but not on mount (the first load does).
  const seenTurns = useRef(turns)
  useEffect(() => {
    if (seenTurns.current === turns) return
    seenTurns.current = turns
    load('refresh')
  }, [turns, load])

  return { held: state.held, landed: state.landed, readAt: state.readAt, error: state.error, load }
}
