import { useCallback, useEffect, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  answerAgentAsk,
  closeAgentSession,
  copyAgentNow,
  getAgentLaunchOptions,
  getAgentDiff,
  getAgentJobLog,
  getAgentMockup,
  getAgentSession,
  getArchivedChat,
  getAgentTurns,
  getLoomStatus,
  listActiveAgentSessions,
  listAgentArchives,
  listLoomWorkspaces,
  listNeedsYou,
  listMyAgentSessions,
  listProjectAgentSessions,
  sendAgentReply,
  skipAgentWrapUp,
  startAgentSession,
} from '@/api/agentSessions'
import type { AgentSession, StartAgentInput } from '@/api/agentSessions'
import type { AnswerBody } from '@/api/loomTypes'
import { usePublicSettings } from '@/hooks/useSystemSettings'
import {
  AGENT_POLL_IDLE_MS,
  AGENT_POLL_OPEN_MS,
  agentPollMs,
  agentSessionQueryKey,
  sessionsByItem,
} from '@/utils/agentSession'
import { agentDiffQueryKey } from '@/utils/agentChanges'
import { agentJobLogQueryKey, appendLog, drainAgain, logAfter, logInterval, logStopped, type HeldLog } from '@/utils/agentJobs'
import { agentMockupQueryKey } from '@/utils/agentMockup'
import { namespacedKey } from '@/utils/namespacedKey'
import { needsYouBadge } from '@/utils/needsYou'
import { mergeTurns, turnsQuery, type HeldTurns, type TurnsLoad } from '@/utils/loomTurns'

/** Whether the loom integration is on, and loom's web URL ('' when unset). */
export function useLoomSettings(): { enabled: boolean; webUrl: string } {
  const { data } = usePublicSettings()
  return {
    enabled: data?.loom_enabled === true,
    webUrl: typeof data?.loom_web_url === 'string' ? data.loom_web_url : '',
  }
}

/** The item's agent session; polled fast while the Agents dock shows it (`tabOpen`), slowly otherwise, or every `refetchMs` when set. */
export function useAgentSession(
  projectKey: string,
  itemNumber: number,
  opts: { enabled: boolean; tabOpen: boolean; namespace?: string; refetchMs?: number },
) {
  return useQuery({
    queryKey: agentSessionQueryKey(projectKey, itemNumber, opts.namespace),
    queryFn: () => getAgentSession(projectKey, itemNumber, opts.namespace),
    enabled: opts.enabled && !!projectKey && itemNumber > 0,
    refetchInterval: (query) => opts.refetchMs ?? agentPollMs(query.state.data, opts.tabOpen),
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

/** The number of waiting sessions for the sidebar badge (undefined when none); shares useNeedsYou's cache entry. */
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
 * useAgentLaunchOptions reads loom's accounts and their usage for the Start dialog, per repository.
 * A failure is final (no retry): the dialog then hides the picker and loom uses its default account.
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
  const qc = useQueryClient()
  const invalidate = useInvalidateAgentSession(projectKey, itemNumber, namespace)
  return useMutation({
    mutationFn: (input: StartAgentInput) => startAgentSession(projectKey, itemNumber, input, namespace),
    // A start moves the item to in progress, so its views refresh too.
    onSettled: () =>
      Promise.all([
        invalidate(),
        qc.invalidateQueries({ queryKey: namespacedKey(['projects', projectKey, 'items'], namespace) }),
      ]),
  })
}

/** Invalidates what a close request changes: the session view, the project's rows, the Feed and the Agents dock. */
function useInvalidateAgentSession(projectKey: string, itemNumber: number, namespace?: string) {
  const qc = useQueryClient()
  return () =>
    Promise.all([
      qc.invalidateQueries({ queryKey: agentSessionQueryKey(projectKey, itemNumber, namespace) }),
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'agent-sessions'] }),
      qc.invalidateQueries({ queryKey: NEEDS_YOU_KEY }),
      qc.invalidateQueries({ queryKey: MY_AGENTS_KEY }),
    ])
}

/** Closes the item's session; also the retry of a failed close. */
export function useCloseAgentSession(projectKey: string, itemNumber: number, namespace?: string) {
  const invalidate = useInvalidateAgentSession(projectKey, itemNumber, namespace)
  return useMutation({
    mutationFn: () => closeAgentSession(projectKey, itemNumber, namespace),
    onSettled: invalidate,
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
 * query's data is the whole held log. While `live` it reads every 2 s; when `live` turns false for the same job it
 * drains, reading again at once while each read brings new text, because a read is at most 64 KiB. The key sits outside
 * `projects` and the session view's key, so a send or an answer never re-reads a log; it never retries, and does not
 * read on focus or reconnect. A mount reads again, after the held end while the log is still cached. Mount it under a
 * `key` of the job; `reload` reads again (after a `stopped` read, too).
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
  const { refetch, error, dataUpdatedAt } = query
  const stopped = logStopped(error)

  // Drain: a job that stops being live is read again until a read brings nothing new.
  const draining = useRef(false)
  const wasLive = useRef({ job, live })
  const before = useRef<HeldLog | undefined>(undefined)
  useEffect(() => {
    const prev = wasLive.current
    wasLive.current = { job, live }
    if (prev.job !== job) {
      draining.current = false
      return
    }
    if (prev.live && !live && !stopped) {
      draining.current = true
      before.current = qc.getQueryData<HeldLog>(key)
      void refetch()
    }
    // `key` and `stopped` are read at the moment `live` falls; neither starts a drain.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [job, live])
  useEffect(() => {
    if (!draining.current) return
    const now = qc.getQueryData<HeldLog>(key)
    if (drainAgain(before.current, now)) {
      before.current = now
      void refetch()
    } else {
      draining.current = false
    }
    // Runs when a read lands; `refetch` and `key` are not triggers.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dataUpdatedAt])

  // A failed read ends the drain; the held log stays as it is.
  useEffect(() => {
    if (error) draining.current = false
  }, [error])

  return { log: query.data, error, stopped, reload: () => void refetch() }
}

export function useSendAgentReply(projectKey: string, itemNumber: number, namespace?: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (text: string) => sendAgentReply(projectKey, itemNumber, text, namespace),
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
  /** The last read's error, null when it succeeded; held pages stay. */
  error: unknown
  load: (kind: TurnsLoad) => void
}

/**
 * useAgentTurns holds the session's conversation pages: the newest on mount, earlier pages on
 * request, and a refresh every 5 s while `live`. One read is in flight at a time. Mount it under a
 * `key` of the loom session ID, so a new session starts from nothing.
 */
export function useAgentTurns(projectKey: string, itemNumber: number, live: boolean, namespace?: string): AgentTurns {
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
      getAgentTurns(projectKey, itemNumber, query, namespace)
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
    [projectKey, itemNumber, namespace],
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
