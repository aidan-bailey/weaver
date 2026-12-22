// Sends from the agent chat: draws each message at once, posts it, and follows it in loom's list and the loaded
// turns until its turn takes its place. The rules are pure, in `utils/agentSends.ts`; the record is in
// `utils/agentSendStore.ts`, outside React, so a send outlives the component that made it.
import { useCallback, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { sendAgentReply } from '@/api/agentSessions'
import type { Session } from '@/api/loomTypes'
import { agentSessionQueryKey } from '@/utils/agentSession'
import { getSends, subscribeSends, updateSends } from '@/utils/agentSendStore'
import {
  accept,
  anchor,
  begin,
  carries,
  drop,
  fail,
  HANDED_WAIT_MS,
  hasSendModes,
  hide,
  observe,
  rows as waitingRows,
  settle,
  type LocalSend,
  type WaitingRow,
} from '@/utils/agentSends'
import type { HeldTurns } from '@/utils/loomTurns'
import type { ChatSendMode } from '@/utils/sendMode'

/** The longest a POST waits for the transcript's first page. */
const FIRST_PAGE_WAIT_MS = 3000

/** The sends waiting for their session's first page, to post: each is told the newest turn's id. */
const awaitingPage = new Map<string, Set<(sinceTurn: number) => void>>()

/**
 * Resolves once the session's first page has landed, having given the send its `sinceTurn` from it, or after
 * `FIRST_PAGE_WAIT_MS` without one. Without that id, an older turn with the same text would carry the send.
 */
function firstPage(sessionKey: string, key: string): Promise<void> {
  const waiters = awaitingPage.get(sessionKey) ?? new Set<(sinceTurn: number) => void>()
  awaitingPage.set(sessionKey, waiters)
  return new Promise((resolve) => {
    const done = (sinceTurn: number) => {
      clearTimeout(timer)
      waiters.delete(done)
      updateSends(sessionKey, (s) => anchor(s, key, sinceTurn))
      resolve()
    }
    const timer = setTimeout(() => done(-1), FIRST_PAGE_WAIT_MS)
    waiters.add(done)
  })
}

function newestTurn(held: HeldTurns | undefined): number {
  return held?.turns[held.turns.length - 1]?.id ?? -1
}

/** When the next turns read is owed: the earliest end of a wait that no landed read has reached, else null. */
function nextRead(sends: LocalSend[], readAt: number): number | null {
  const ends = sends.flatMap((s) => (s.state === 'accepted' && s.leftAt !== null ? [s.leftAt + HANDED_WAIT_MS] : []))
  const owed = ends.filter((end) => end > readAt)
  return owed.length === 0 ? null : Math.min(...owed)
}

let made = 0

export interface AgentSends {
  rows: WaitingRow[]
  /** Loom has send modes. */
  modes: boolean
  /** Bumps on each send, so the pane scrolls to the end. */
  sent: number
  send: (text: string, mode: ChatSendMode | null) => void
  /** Sends the row's text again; `row.retry` says in which mode. */
  retry: (row: WaitingRow) => void
  dismiss: (row: WaitingRow) => void
}

interface UseAgentSendsArgs {
  /** Weaver's agent session id. */
  sessionKey: string
  projectKey: string
  itemNumber: number
  namespace?: string
  session: Session
  /** The transcript, absent where there is none: there a message is not followed once loom no longer lists it. */
  turns?: { held: HeldTurns | undefined; readAt: number; refresh: () => void }
}

export function useAgentSends({ sessionKey, projectKey, itemNumber, namespace, session, turns }: UseAgentSendsArgs): AgentSends {
  const qc = useQueryClient()
  const subscribe = useCallback((listener: () => void) => subscribeSends(sessionKey, listener), [sessionKey])
  const state = useSyncExternalStore(subscribe, () => getSends(sessionKey))
  const [sent, setSent] = useState(0)
  const modes = hasSendModes(session)
  const undelivered = session.undelivered
  const follow = turns !== undefined
  const held = turns?.held
  const readAt = turns?.readAt ?? 0
  const refresh = useRef(turns?.refresh)
  useEffect(() => {
    refresh.current = turns?.refresh
  })

  const readSession = useCallback(() => {
    void qc.invalidateQueries({ queryKey: agentSessionQueryKey(projectKey, itemNumber, namespace) })
  }, [qc, projectKey, itemNumber, namespace])

  // Before the paint: until a send made before the page has its `sinceTurn`, an older turn with its text hides it.
  useLayoutEffect(() => {
    if (held !== undefined) awaitingPage.get(sessionKey)?.forEach((done) => done(newestTurn(held)))
  }, [sessionKey, held])

  // Also on a change of the sends: React Query keeps an unchanged list by reference, so a message delivered at
  // once would never be seen to have left it. Only of their states and ids, which `observe` moves one way: were
  // its other writes to run it again, two hosts holding views of different ages would undo each other for ever.
  // A host with no transcript follows no accepted message, so it reads the list only to adopt an unanswered send.
  const changes = state.sends.map((s) => `${s.key} ${s.state} ${s.id}`).join('\n')
  const observes = follow || state.sends.some((s) => s.failure === 'unanswered')
  useEffect(() => {
    if (observes) updateSends(sessionKey, (s) => observe(s, undelivered, Date.now()))
  }, [sessionKey, undelivered, changes, observes])

  useEffect(() => {
    if (held !== undefined) updateSends(sessionKey, (s) => settle(s, held.turns, readAt, modes).state)
  }, [sessionKey, held, readAt, modes])

  // A turn carries a message loom still lists: the list is stale, and its entries are always drawn, so read the
  // session again, once for each message.
  const reread = useRef(new Set<string>())
  useEffect(() => {
    if (held === undefined) return
    const stale = state.sends.filter(
      (send) =>
        !reread.current.has(send.id) &&
        (undelivered ?? []).some((entry) => entry.id === send.id) &&
        held.turns.some((turn) => carries(turn, send)),
    )
    if (stale.length === 0) return
    for (const send of stale) reread.current.add(send.id)
    readSession()
  }, [held, undelivered, state.sends, readSession])

  // A message that left loom's list is given up only by a turns read begun late enough, so make one then.
  const due = follow ? nextRead(state.sends, readAt) : null
  useEffect(() => {
    if (due === null) return
    const timer = setTimeout(() => refresh.current?.(), Math.max(0, due - Date.now()))
    return () => clearTimeout(timer)
  }, [due, readAt])

  // The POST is not tied to this component: what it does after works on the store and the query client.
  async function post(key: string, text: string, mode: ChatSendMode | null): Promise<void> {
    if (turns !== undefined && turns.held === undefined) await firstPage(sessionKey, key)
    try {
      const answer = await sendAgentReply(projectKey, itemNumber, text, mode, namespace)
      updateSends(sessionKey, (s) => accept(s, key, answer, { follow, modes }))
      turns?.refresh()
    } catch (error: unknown) {
      updateSends(sessionKey, (s) => fail(s, key, error))
    }
    readSession()
  }

  function send(text: string, mode: ChatSendMode | null): void {
    const asked = modes ? mode : null
    const key = `local-${Date.now()}-${++made}`
    const knownIds = (undelivered ?? []).map((entry) => entry.id)
    updateSends(sessionKey, (s) => begin(s, { key, text, mode: asked, knownIds, sinceTurn: newestTurn(held) }))
    setSent((n) => n + 1)
    void post(key, text, asked)
  }

  /** Forgets the row's message, and stops drawing loom's entry of it, which loom drops by itself. */
  function dismiss(row: WaitingRow): void {
    updateSends(sessionKey, (s) => drop(row.kind === 'waiting' ? hide(s, row.id) : s, row.key))
  }

  function retry(row: WaitingRow): void {
    const last = getSends(sessionKey).sends.find((s) => s.key === row.key)
    const mode = row.retry === 'when_finished' ? 'when_finished' : last ? last.mode : row.mode
    dismiss(row)
    send(row.text, mode)
  }

  const all = waitingRows(state, undelivered, held?.turns ?? [])
  return {
    // With no transcript there is no turn for a handed message to give way to, so it has no row.
    rows: follow ? all : all.filter((row) => row.kind !== 'handed'),
    modes,
    sent,
    send,
    retry,
    dismiss,
  }
}
