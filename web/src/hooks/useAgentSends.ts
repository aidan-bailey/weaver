// Sends from the agent chat: draws each message at once, posts it, and follows it in loom's list and the loaded
// turns until its turn takes its place. The rules are pure, in `utils/agentSends.ts`; the record is in
// `utils/agentSendStore.ts`, outside React, so a send outlives the component that made it. A `next_step` message is
// also kept in `localStorage` (`utils/agentSteered.ts`), for the one Claude reads mid-turn, and so is one of any mode that
// loom's cut may have taken from its turn, once `settle` finds that. It also stops a turn, and cancels or sends on a
// waiting message.
import { useCallback, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react'
import { useTranslation } from 'react-i18next'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  cancelAgentMessage,
  getAgentSession,
  interruptAgent,
  sendAgentMessageNow,
  sendAgentReply,
  type AgentSessionView,
} from '@/api/agentSessions'
import { getNamespaceSlug } from '@/api/client'
import type { Session } from '@/api/loomTypes'
import { NO_EXTRAS, type SendExtras } from '@/utils/agentMessage'
import { agentSessionQueryKey, canReply } from '@/utils/agentSession'
import { getSends, subscribeSends, updateSends } from '@/utils/agentSendStore'
import {
  accept,
  adopt,
  anchor,
  begin,
  cancelled,
  carries,
  commandWaits,
  drop,
  endCommands,
  fail,
  HANDED_WAIT_MS,
  hasSendModes,
  hide,
  inConversation,
  nextRead,
  noticeStands,
  observe,
  rows as waitingRows,
  settle,
  type SendsState,
} from '@/utils/agentSends'
import {
  followSteered,
  forgetSteered,
  loadSteered,
  recordAfterAnswer,
  restoreSends,
  saveSteered,
  settleSteered,
  steeredAfter,
  stopAfter,
  type SteeredMessage,
} from '@/utils/agentSteered'
import { getLocalizedError } from '@/utils/apiError'
import type { MessageDraft } from '@/utils/boxDraft'
import type { HeldTurns } from '@/utils/loomTurns'
import type { ChatSendMode } from '@/utils/sendMode'
import type { WaitingRow } from '@/utils/waitingRow'
import { useReplyDraft, type ReplyDraft } from './useReplyDraft'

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

/** Changes the browser's stored record of the session's `next_step` messages and of those drawn as read mid-turn. */
function record(sessionKey: string, fn: (list: SteeredMessage[]) => SteeredMessage[]): void {
  const list = loadSteered(localStorage, sessionKey)
  const next = fn(list)
  if (next !== list) saveSteered(localStorage, sessionKey, next, Date.now())
}

/** Applies `fn` to the session's sends and keeps the stored record with them, written first: a render reads it. */
function apply(sessionKey: string, fn: (s: SendsState) => SendsState): void {
  const before = getSends(sessionKey)
  const next = fn(before)
  if (next === before) return
  record(sessionKey, (list) => followSteered(list, next.sends, next.conversation, Date.now()))
  updateSends(sessionKey, () => next)
}

const NONE_STEERED = new Map<number, SteeredMessage[]>()

let made = 0

export interface AgentSends {
  rows: WaitingRow[]
  /** Loom has send modes. */
  modes: boolean
  /** Bumps on each send, so the pane scrolls to the end. */
  sent: number
  /** `slug`: the namespace of the click, for a message whose files uploaded since. */
  send: (text: string, mode: ChatSendMode | null, extras?: SendExtras, slug?: string) => void
  /** Sends the row's message again, its tags and files with it; `row.retry` says in which mode. */
  retry: (row: WaitingRow) => void
  dismiss: (row: WaitingRow) => void
  /** Moves the row's message back into the box, to be changed; absent while the session has no box. */
  edit?: (row: WaitingRow) => void
  /** The box is empty, so a message can go back in it. */
  canEdit: boolean
  /** What the box holds, for `ReplyBox`. */
  box: ReplyDraft
  /** The messages read mid-turn, by the id of the turn each is drawn after. */
  steered: Map<number, SteeredMessage[]>
  /** The turn after which to say it was stopped, null for none. */
  stopAfter: number | null
  stop: () => void
  /** A stop is still out. */
  stopping: boolean
  /** What the last stop, cancel or send has to say, shown under the box. */
  notice: string | null
  cancel: (row: WaitingRow) => void
  sendNow: (row: WaitingRow) => void
  /** The key of the row a cancel or send-now is out for. */
  acting: string | null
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
  /** The box's draft, for a host that keeps one longer than it is mounted (the dock, across a switch of item). */
  replyDraft?: MessageDraft
}

export function useAgentSends({ sessionKey, projectKey, itemNumber, namespace, session, turns, replyDraft }: UseAgentSendsArgs): AgentSends {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const box = useReplyDraft(sessionKey, replyDraft)
  const subscribe = useCallback((listener: () => void) => subscribeSends(sessionKey, listener), [sessionKey])
  const state = useSyncExternalStore(subscribe, () => getSends(sessionKey))
  const [sent, setSent] = useState(0)
  // With the waiting message it is about ('' for none), which takes it away once delivered.
  const [notice, setNotice] = useState<{ text: string; id: string; since: number } | null>(null)
  const [stopping, setStopping] = useState(false)
  const [acting, setActing] = useState<string | null>(null)
  const modes = hasSendModes(session)
  const undelivered = session.undelivered
  const follow = turns !== undefined
  const held = turns?.held
  const readAt = turns?.readAt ?? 0
  const refresh = useRef(turns?.refresh)
  useEffect(() => {
    refresh.current = turns?.refresh
  })

  // The view the host's query holds, with when it landed: `observe` needs the list and its age from one read.
  // Disabled, so it only watches; the host's own query does the reading.
  const { data: view, dataUpdatedAt: viewAt } = useQuery({
    queryKey: agentSessionQueryKey(projectKey, itemNumber, namespace),
    queryFn: () => getAgentSession(projectKey, itemNumber, namespace),
    enabled: false,
  })

  /** Resolves once the session has been read again. */
  const readSession = useCallback(
    () => qc.invalidateQueries({ queryKey: agentSessionQueryKey(projectKey, itemNumber, namespace) }),
    [qc, projectKey, itemNumber, namespace],
  )

  // Before the paint, and so before `settle`: in a new conversation the older sends lose their `sinceTurn`, and a
  // send made before this page gets its own from it. Until then either could be drawn wrongly.
  useLayoutEffect(() => {
    if (held === undefined) return
    updateSends(sessionKey, (s) => inConversation(s, held.conversation))
    awaitingPage.get(sessionKey)?.forEach((done) => done(newestTurn(held)))
  }, [sessionKey, held])

  // Once there are turns to draw beside: the messages that still waited when the page was left, or that a host with
  // no transcript sent. Before `observe`, which notes where each stands.
  const restored = useRef('')
  useLayoutEffect(() => {
    if (held === undefined || restored.current === sessionKey) return
    restored.current = sessionKey
    updateSends(sessionKey, (s) => restoreSends(s, loadSteered(localStorage, sessionKey)))
  }, [sessionKey, held])

  // On each read of the view, also one with an unchanged list: a message delivered at once is never listed, and
  // only a read after it was accepted shows that it left. On a change of the sends' states and ids too, for an
  // unanswered one to adopt an entry already listed. Before the paint, or its failed row and the entry both show.
  // A host with no transcript only adopts: were it to write `leftAt`, its view, which may be of another age than
  // the chat's, would undo what the chat noted.
  const changes = state.sends.map((s) => `${s.key} ${s.state} ${s.id}`).join('\n')
  useLayoutEffect(() => {
    if (!follow) apply(sessionKey, (s) => adopt(s, undelivered, Date.now()))
    else if (view?.loom) {
      const { undelivered: listed, status } = view.loom
      apply(sessionKey, (s) => endCommands(observe(s, listed, Date.now(), viewAt), status, viewAt))
    }
  }, [sessionKey, follow, view, viewAt, undelivered, changes])

  // A failed message is never read mid-turn. On every host: one that ended its send when the POST answered has only
  // the record left to say it was sent. Also after a change of the sends, which is when such a record is written.
  useLayoutEffect(() => {
    const failed = (undelivered ?? []).filter((entry) => entry.failed).map((entry) => entry.id)
    if (failed.length > 0) record(sessionKey, (list) => forgetSteered(list, failed))
  }, [sessionKey, undelivered, changes])

  useEffect(() => {
    if (held === undefined) return
    const before = getSends(sessionKey)
    const { state: after, steered } = settle(before, held.turns, readAt, modes, held.earlier)
    if (after === before) return
    // The record first: the render that drops a row draws its message in the transcript.
    record(sessionKey, (list) => settleSteered(list, before.sends, after.sends, steered, held.conversation, Date.now()))
    updateSends(sessionKey, () => after)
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
    void readSession()
  }, [held, undelivered, state.sends, readSession])

  // A message that left loom's list is given up only by a turns read begun late enough, so make one then, and
  // again until one lands: a failed read moves nothing here, and an idle agent's turns aren't polled.
  const due = follow ? nextRead(state.sends, readAt) : null
  useEffect(() => {
    if (due === null) return
    let timer: ReturnType<typeof setTimeout>
    const arm = (ms: number) => {
      timer = setTimeout(() => {
        refresh.current?.()
        arm(HANDED_WAIT_MS)
      }, ms)
    }
    arm(Math.max(0, due - Date.now()))
    return () => clearTimeout(timer)
  }, [due, readAt])

  // The POST is not tied to this component: what it does after works on the store and the query client.
  async function post(key: string, text: string, mode: ChatSendMode | null, slug: string, extras: SendExtras): Promise<void> {
    if (turns !== undefined && turns.held === undefined) await firstPage(sessionKey, key)
    try {
      const answer = await sendAgentReply(projectKey, itemNumber, text, mode, slug, {
        tags: extras.tags.map((tag) => tag.ref),
        attachments: extras.files.map((file) => file.id),
      })
      const out = getSends(sessionKey).sends.find((s) => s.key === key)
      const now = qc.getQueryData<AgentSessionView | null>(agentSessionQueryKey(projectKey, itemNumber, namespace))
      // `session` is the one of the send.
      const waits = commandWaits(session.status, now?.loom?.status)
      apply(sessionKey, (s) => accept(s, key, answer, { follow, modes, waits }, Date.now()))
      if (!follow) record(sessionKey, (list) => recordAfterAnswer(list, out, answer, session.status, Date.now()))
      if (answer.refused) {
        const why = t(`errors.${answer.refused.key}`, { message: answer.refused.message })
        setNotice({ text: t('agent.reply.waits', { why }), id: answer.id, since: Date.now() })
      }
      refresh.current?.()
    } catch (error: unknown) {
      updateSends(sessionKey, (s) => fail(s, key, error))
    }
    void readSession()
  }

  // The namespace is resolved now: without one the request takes the one that is active when it goes out, which may be later.
  function send(
    text: string,
    mode: ChatSendMode | null,
    extras: SendExtras = NO_EXTRAS,
    slug = namespace ?? getNamespaceSlug() ?? 'default',
  ): void {
    const asked = modes ? mode : null
    const key = `local-${Date.now()}-${++made}`
    const knownIds = (undelivered ?? []).map((entry) => entry.id)
    setNotice(null)
    // Before the first page no turn is known to be newest: should that page not say in time, the send has a time.
    const sentAt = held === undefined ? Date.now() : undefined
    const { tags, files } = extras
    updateSends(sessionKey, (s) =>
      begin(s, { key, text, tags, files, mode: asked, knownIds, sinceTurn: newestTurn(held), sentAt }),
    )
    setSent((n) => n + 1)
    void post(key, text, asked, slug, extras)
  }

  /** Forgets the row's message, and stops drawing loom's entry of it, which loom drops by itself. */
  function dismiss(row: WaitingRow): void {
    if (row.kind === 'waiting') record(sessionKey, (list) => forgetSteered(list, [row.id]))
    updateSends(sessionKey, (s) => drop(row.kind === 'waiting' ? hide(s, row.id) : s, row.key))
  }

  function retry(row: WaitingRow): void {
    const last = getSends(sessionKey).sends.find((s) => s.key === row.key)
    const mode = row.retry === 'when_finished' ? 'when_finished' : last ? last.mode : row.mode
    dismiss(row)
    // The record's own: a listed row's text is what the reader made of loom's.
    send(last?.text ?? row.text, mode, last)
  }

  function edit(row: WaitingRow): void {
    const last = getSends(sessionKey).sends.find((s) => s.key === row.key)
    if (last !== undefined && box.putBack(last)) dismiss(row)
  }

  /** A notice about no particular message. */
  function say(text: string): void {
    setNotice({ text, id: '', since: Date.now() })
  }

  // The buttons come back only once the session has been read again: until then the page still says the turn runs,
  // and a second interrupt would cut the next one.
  async function stop(): Promise<void> {
    setStopping(true)
    try {
      const { interrupted } = await interruptAgent(projectKey, itemNumber, namespace)
      if (interrupted) setNotice(null)
      else say(t('agent.reply.notWorking'))
    } catch (error: unknown) {
      say(getLocalizedError(error, t, 'agent.reply.actionFailed'))
    }
    refresh.current?.()
    await readSession()
    setStopping(false)
  }

  /** A cancel or a send-now of a row's message. */
  async function act(row: WaitingRow, call: () => Promise<unknown>): Promise<void> {
    setActing(row.key)
    setNotice(null)
    try {
      await call()
    } catch (error: unknown) {
      say(getLocalizedError(error, t, 'agent.reply.actionFailed'))
    }
    refresh.current?.()
    await readSession()
    setActing(null)
  }

  function cancel(row: WaitingRow): void {
    void act(row, async () => {
      await cancelAgentMessage(projectKey, itemNumber, row.id, namespace)
      record(sessionKey, (list) => forgetSteered(list, [row.id]))
      apply(sessionKey, (s) => cancelled(s, row.id, row.key))
    })
  }

  function sendNow(row: WaitingRow): void {
    void act(row, () => sendAgentMessageNow(projectKey, itemNumber, row.id, namespace))
  }

  // Read on each render: the record lives in storage, and `settle` writes it before it drops the send.
  const steered =
    held === undefined
      ? NONE_STEERED
      : steeredAfter(loadSteered(localStorage, sessionKey), held.turns, held.conversation, held.earlier)

  const all = waitingRows(state, undelivered, held?.turns ?? [], held?.earlier ?? null)
  return {
    // With no transcript there is no turn for a handed message or a command to give way to, so it has no row.
    rows: follow ? all : all.filter((row) => row.kind !== 'handed' && row.kind !== 'command'),
    modes,
    sent,
    send,
    retry,
    dismiss,
    edit: canReply(session) ? edit : undefined,
    canEdit: !box.holds,
    box,
    steered,
    stopAfter: held === undefined ? null : stopAfter(session.interrupted_at, held.turns),
    stop: () => void stop(),
    stopping,
    notice: notice && noticeStands(notice, view?.loom?.undelivered, view?.loom ? viewAt : 0) ? notice.text : null,
    cancel,
    sendNow,
    acting,
  }
}
