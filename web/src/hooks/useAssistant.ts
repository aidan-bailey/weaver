import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useMutation, useQuery, useQueryClient, type UseQueryResult } from '@tanstack/react-query'
import {
  answerAssistantApproval,
  createItemConversation,
  createTempConversation,
  getAssistantConversation,
  getAssistantStatus,
  listAssistantAgents,
  listAssistantTabs,
  newAssistantChat,
  sendAssistantMessage,
  streamAssistantEvents,
} from '@/api/assistant'
import type {
  AssistantAgent,
  AssistantItemRef,
  AssistantPageContext,
  AssistantPickRef,
  AssistantSendAnswer,
  AssistantStoredPick,
  AssistantStoredTag,
  AssistantTab,
  AssistantTagRef,
} from '@/api/assistantTypes'
import { AGENT_POLL_IDLE_MS } from '@/utils/agentSession'
import { agentChats, waitingAgentChatCount } from '@/utils/agentChats'
import { finishedChats, waitingChats } from '@/utils/needsYou'
import { assistantScreensKey } from '@/hooks/useAssistantScreens'
import { assistantEventChangesData, bareToolName } from '@/utils/assistantRefresh'
import {
  acceptAnswer,
  answeredSends,
  EMPTY_TRANSCRIPT,
  loadTranscript,
  newSendKey,
  prependOlder,
  receiveEvent,
  rereadAfter,
  startSend,
  unloadedTranscript,
  type AcceptedSend,
  type PendingSend,
  type TranscriptState,
} from '@/utils/assistantTranscript'
import type { ChatSendMode } from '@/utils/sendMode'

/** Pause before reconnecting after a failed load or stream. */
const RETRY_MS = 2000
/** Pause before reconnecting after the server ended the stream cleanly. */
const RECONNECT_MS = 250

export function useAssistantStatus(enabled: boolean) {
  return useQuery({
    queryKey: ['assistant', 'status'],
    queryFn: getAssistantStatus,
    enabled,
    retry: false,
  })
}

export const ASSISTANT_TABS_KEY = ['assistant', 'tabs'] as const
export const ASSISTANT_AGENTS_KEY = ['assistant', 'agents'] as const

/** Pause between tab list refetches while a chat is replying or waiting for approval, or a draft shows. */
const TABS_POLL_MS = 5000

/**
 * The caller's open chats. While the panel is open and any chat is busy the
 * list is polled, so the strip's markers stay current; a closed panel shows
 * no markers, so it doesn't poll. It is polled too while the panel shows a
 * draft (`draftShown`), so a chat a run makes for the item replaces the draft.
 */
export function useAssistantTabs(enabled: boolean, panelOpen: boolean, draftShown: boolean) {
  return useQuery({
    queryKey: ASSISTANT_TABS_KEY,
    queryFn: listAssistantTabs,
    enabled,
    refetchInterval: (q) =>
      panelOpen && (draftShown || q.state.data?.some((t) => t.turn_in_flight || t.awaiting_approval)) ? TABS_POLL_MS : false,
  })
}

/** The agents a chat can talk to, for the dock's + menu. It never polls: the list changes when an admin edits agents. */
export function useAssistantAgents(enabled: boolean): UseQueryResult<AssistantAgent[]> {
  return useQuery({ queryKey: ASSISTANT_AGENTS_KEY, queryFn: listAssistantAgents, enabled })
}

/**
 * The chat list read at the loom lists' idle rate: the options every derived view of the list shares,
 * so that they share one cache entry and one poll.
 */
function idleTabsQuery(enabled: boolean) {
  return {
    queryKey: ASSISTANT_TABS_KEY,
    queryFn: listAssistantTabs,
    enabled,
    refetchInterval: AGENT_POLL_IDLE_MS,
  }
}

/**
 * The item chats that wait on the user (approval pending, or a `needs_you` verdict), the longest
 * waiting first. It shares the chat list's cache entry and polls it at the loom lists' idle rate, so
 * a closed dock still keeps the Feed current.
 */
export function useWaitingChats(enabled: boolean): UseQueryResult<AssistantTab[]> {
  return useQuery({
    ...idleTabsQuery(enabled),
    select: waitingChats,
  })
}

/**
 * The idle item chats judged done and awaiting review, the newest first. It shares the chat list's
 * cache entry and polls it at the loom lists' idle rate, as useWaitingChats does.
 */
export function useFinishedChats(enabled: boolean): UseQueryResult<AssistantTab[]> {
  return useQuery({
    ...idleTabsQuery(enabled),
    select: finishedChats,
  })
}

/** The number of chats that need an answer (a finished chat does not count), undefined when none or before the list loads. */
export function useWaitingChatCount(enabled: boolean): number | undefined {
  return useQuery({
    ...idleTabsQuery(enabled),
    select: (tabs: AssistantTab[]) => waitingChats(tabs).length || undefined,
  }).data
}

/** The number of agent chats that need an answer (the Assistant's own chats do not count), undefined when none or before the list loads. */
export function useWaitingAgentChatCount(enabled: boolean): number | undefined {
  return useQuery({
    ...idleTabsQuery(enabled),
    select: waitingAgentChatCount,
  }).data
}

/**
 * The caller's open agent chats (item chats of any agent but the plain Assistant), those that need
 * them first. It shares the chat list's cache entry and polls it at the loom lists' idle rate.
 */
export function useAgentChats(enabled: boolean): UseQueryResult<AssistantTab[]> {
  return useQuery({
    ...idleTabsQuery(enabled),
    select: agentChats,
  })
}

function pause(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const t = setTimeout(resolve, ms)
    signal.addEventListener('abort', () => {
      clearTimeout(t)
      resolve()
    }, { once: true })
  })
}

/** The loaded transcript and the conversation it is of. */
type Loaded = { id: string; state: TranscriptState } | null

/**
 * One conversation while the panel is open: loads the transcript, streams
 * events after its last_seq, and on a dropped or ended stream reloads the
 * transcript (the server ends it on a new chat or a runner restart, when
 * sequence numbers start again) and reconnects. A null id (a draft tab) has
 * an empty transcript and no load or stream; a new id aborts the old loop.
 *
 * Sends go through beginSend, then acceptSend or dropSend. Each reload
 * replaces the whole transcript, and may read it before or after the server
 * stored a message that is still being sent, so the unsettled sends are kept
 * apart, for every chat, and drawn into each load that does not hold their
 * message; a chat still loading shows its sends instead of nothing. The server
 * also announces a stored message to every tab, which settles the send here
 * when that comes before its answer. A message whose send failed is taken out
 * by the server with no word of it, so after a failed send call reload.
 *
 * A message sent while a turn runs waits: `state.waiting` is the server's list
 * of those, and `sends` this chat's unsettled sends, which
 * `assistantWaitingRows` draws together. A send is a row or a message of the
 * transcript, and changes from one to the other as the server decides.
 */
export function useAssistantConversation(open: boolean, conversationId: string | null) {
  // Both are tagged with the conversation they belong to, so switching tabs
  // never shows the previous tab's transcript or error while the next loads.
  // The refs are the truth, so a load or an event that comes between a send and
  // the next render still sees it, and an announced message settles against the
  // transcript and the sends of the same moment; the states render them.
  const loadedRef = useRef<Loaded>(null)
  const [loaded, setLoaded] = useState<Loaded>(null)
  const updateLoaded = useCallback((update: (l: Loaded) => Loaded) => {
    loadedRef.current = update(loadedRef.current)
    setLoaded(loadedRef.current)
  }, [])
  const [failed, setFailed] = useState<{ id: string; err: unknown } | null>(null)
  const [generation, setGeneration] = useState(0)
  const sendsRef = useRef<PendingSend[]>([])
  const [sends, setSends] = useState<PendingSend[]>([])
  const updateSends = useCallback((update: (l: PendingSend[]) => PendingSend[]) => {
    sendsRef.current = update(sendsRef.current)
    setSends(sendsRef.current)
  }, [])
  // The sends answered with a waiting message while a view is being read, which may be too old to list them.
  const acceptedRef = useRef<AcceptedSend[]>([])
  // The turn ends whose view was read again, so one that every reload streams again is followed once.
  const rereadRef = useRef<string[]>([])
  const qc = useQueryClient()

  /** Reloads the transcript and reconnects (after a new chat, or a send that failed). */
  const reload = useCallback(() => setGeneration((g) => g + 1), [])

  useEffect(() => {
    if (!open || conversationId === null) return
    const id = conversationId
    const ctrl = new AbortController()
    void (async () => {
      let reconnecting = false
      while (!ctrl.signal.aborted) {
        let wait = RECONNECT_MS
        try {
          const answered = answeredSends(sendsRef.current, id)
          acceptedRef.current = []
          const view = await getAssistantConversation(id)
          if (ctrl.signal.aborted) return
          // A stream that ended and came back (a new chat, a runner restart) may have missed a show_screen
          // finish, which is what refetches the chat's screens, so they are read again. Only an active
          // list is refetched: a chat whose agent shows no screens still makes no request.
          if (reconnecting) void qc.invalidateQueries({ queryKey: assistantScreensKey(id) })
          reconnecting = true
          // The view holds the newest page only: the earlier messages already loaded are kept, or a
          // switch back from the agent view (which pauses this loop) drops them and loses the
          // user's place in the transcript. The unsettled sends go on after them, at the end.
          const before = loadedRef.current
          const next = loadTranscript(before?.id === id ? before.state : null, view, sendsRef.current, id, answered, acceptedRef.current)
          updateLoaded(() => ({ id, state: next.state }))
          updateSends(() => next.sends)
          setFailed(null)
          await streamAssistantEvents(
            id,
            next.state.lastSeq,
            (e) => {
              const now = loadedRef.current
              if (now?.id === id) {
                const received = receiveEvent(now.state, sendsRef.current, id, e)
                updateLoaded(() => ({ id, state: received.state }))
                updateSends(() => received.sends)
                const reread = rereadAfter(now.state, id, e, rereadRef.current)
                if (reread) {
                  rereadRef.current = reread
                  reload()
                }
              }
              // The strip's busy and approval markers follow the stream.
              if (e.type === 'turn_done' || e.type === 'idle' || e.type === 'approval_requested' || e.type === 'approval_resolved') {
                void qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY })
              }
              // A screen shown: only the chat's list refetches; whether it is new is decided from the list.
              if (e.type === 'tool_finished' && !e.is_error && e.tool && bareToolName(e.tool) === 'show_screen') {
                void qc.invalidateQueries({ queryKey: assistantScreensKey(id) })
              }
              // The assistant edits Weaver through the API, behind React
              // Query's back: refetch what the open pages show.
              if (assistantEventChangesData(e)) {
                void qc.invalidateQueries({ predicate: (q) => q.queryKey[0] !== 'assistant' })
              }
            },
            ctrl.signal,
          )
        } catch (err) {
          if (ctrl.signal.aborted) return
          setFailed({ id, err })
          wait = RETRY_MS
        }
        await pause(wait, ctrl.signal)
      }
    })()
    return () => ctrl.abort()
  }, [open, conversationId, generation, qc, updateLoaded, updateSends, reload])

  const mine = useMemo(() => sends.filter((x) => x.chat === conversationId), [conversationId, sends])
  const state = useMemo(() => {
    if (conversationId === null) return EMPTY_TRANSCRIPT
    if (loaded?.id === conversationId) return loaded.state
    // Still loading: a chat with sends out shows them, not the spinner (a draft's takeover, a switch back mid-send).
    return unloadedTranscript(mine)
  }, [conversationId, loaded, mine])
  const error = failed?.id === conversationId ? failed.err : null

  /** Records a send to `chat` and shows it at once if that chat's transcript is loaded, as `startSend` says; returns its key. */
  const beginSend = useCallback(
    (chat: string, text: string, tags: AssistantStoredTag[], picks: AssistantStoredPick[] = [], mode: ChatSendMode | null = null): string => {
      const key = newSendKey()
      const now = loadedRef.current
      const next = startSend(now?.id === chat ? now.state : null, sendsRef.current, { key, chat, text, tags, picks, mode })
      updateSends(() => next.sends)
      updateLoaded((l) => (next.state ? { id: chat, state: next.state } : l))
      return key
    },
    [updateLoaded, updateSends],
  )

  /** The send was answered: stored, or put on the waiting list. `acceptAnswer` says what is left to do. */
  const acceptSend = useCallback(
    (key: string, answer: AssistantSendAnswer): void => {
      const send = sendsRef.current.find((x) => x.key === key)
      if (!send) return // an event or a load settled it first
      const now = loadedRef.current
      const next = acceptAnswer(now?.id === send.chat ? now.state : null, sendsRef.current, key, answer)
      if ('waiting' in answer) acceptedRef.current = [...acceptedRef.current, { send, entry: answer.waiting }]
      updateSends(() => next.sends)
      updateLoaded((l) => (next.state ? { id: send.chat, state: next.state } : l))
    },
    [updateLoaded, updateSends],
  )

  /** The send failed: it goes, and so does its drawn message. One a load read from the server goes with the caller's reload. */
  const dropSend = useCallback(
    (key: string) => {
      updateSends((l) => l.filter((x) => x.key !== key))
      updateLoaded((l) =>
        l && l.state.items.some((i) => i.key === key)
          ? { id: l.id, state: { ...l.state, items: l.state.items.filter((i) => i.key !== key) } }
          : l,
      )
    },
    [updateLoaded, updateSends],
  )

  // Tagged with the conversation it belongs to, like `loaded` and `failed`.
  const [older, setOlder] = useState<{ id: string; status: 'loading' | 'failed' } | null>(null)
  const olderStatus: 'idle' | 'loading' | 'failed' = older?.id === conversationId ? older.status : 'idle'
  const olderCursor = state?.olderCursor
  /** Loads the page of messages before the first one shown. */
  const loadOlder = useCallback(async () => {
    if (!olderCursor || conversationId === null) return
    setOlder({ id: conversationId, status: 'loading' })
    try {
      const v = await getAssistantConversation(conversationId, olderCursor)
      // A reload in between replaced the transcript; its cursor is its own.
      updateLoaded((l) =>
        l && l.id === conversationId && l.state.olderCursor === olderCursor
          ? { id: l.id, state: prependOlder(l.state, v) }
          : l,
      )
      setOlder((o) => (o?.id === conversationId ? null : o))
    } catch {
      setOlder({ id: conversationId, status: 'failed' })
    }
  }, [conversationId, olderCursor, updateLoaded])

  return { state, sends: mine, error, reload, loadOlder, olderStatus, beginSend, acceptSend, dropSend }
}

/** Sends a message, then refreshes the tab list so the chat shows as working. */
export function useSendAssistantMessage() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({
      conversationId,
      text,
      context,
      tags,
      picks,
      mode,
    }: {
      conversationId: string
      text: string
      context: AssistantPageContext | null
      tags: AssistantTagRef[]
      picks?: AssistantPickRef[]
      mode?: ChatSendMode | null
    }) => sendAssistantMessage(conversationId, text, context, tags, picks, mode),
    // Not awaited: the send's own answer never waits on the tab list's refetch.
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY })
    },
  })
}

export function useAnswerAssistantApproval() {
  return useMutation({
    mutationFn: ({ conversationId, approvalId, allow, forChat }: { conversationId: string; approvalId: string; allow: boolean; forChat: boolean }) =>
      answerAssistantApproval(conversationId, approvalId, allow, forChat),
  })
}

export function useNewAssistantChat() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (conversationId: string) => newAssistantChat(conversationId),
    // New chat deletes the chat's screens too, so the page's list of them is stale.
    onSettled: (_data, _err, conversationId) =>
      Promise.all([
        qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY }),
        qc.invalidateQueries({ queryKey: assistantScreensKey(conversationId) }),
      ]),
  })
}

/** Creates (or reopens) an item's chat with an agent; the draft tab's first send does this. */
export function useCreateItemConversation() {
  return useMutation({
    mutationFn: ({ item, agent }: { item: AssistantItemRef; agent: string }) => createItemConversation(item, agent),
  })
}

/** Creates a temp chat; the temp chat modal's first send does this. */
export function useCreateTempConversation() {
  return useMutation({ mutationFn: () => createTempConversation() })
}
