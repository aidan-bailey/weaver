import { useCallback, useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  answerAssistantApproval,
  createItemConversation,
  createTempConversation,
  getAssistantConversation,
  getAssistantStatus,
  listAssistantTabs,
  newAssistantChat,
  sendAssistantMessage,
  streamAssistantEvents,
} from '@/api/assistant'
import type { AssistantItemRef, AssistantPageContext, AssistantTagRef } from '@/api/assistantTypes'
import { assistantEventChangesData } from '@/utils/assistantRefresh'
import { applyAssistantEvent, keepOlder, prependOlder, transcriptFromView, type TranscriptState } from '@/utils/assistantTranscript'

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

/** Pause between tab list refetches while a chat is replying or waiting for approval. */
const TABS_POLL_MS = 5000

/**
 * The caller's open chats. While the panel is open and any chat is busy the
 * list is polled, so the strip's markers stay current; a closed panel shows
 * no markers, so it doesn't poll.
 */
export function useAssistantTabs(enabled: boolean, panelOpen: boolean) {
  return useQuery({
    queryKey: ASSISTANT_TABS_KEY,
    queryFn: listAssistantTabs,
    enabled,
    refetchInterval: (q) =>
      panelOpen && q.state.data?.some((t) => t.turn_in_flight || t.awaiting_approval) ? TABS_POLL_MS : false,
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

/** What a draft tab shows: nothing yet. */
const EMPTY_TRANSCRIPT: TranscriptState = { items: [], partial: '', turnInFlight: false, lastSeq: 0 }

/**
 * One conversation while the panel is open: loads the transcript, streams
 * events after its last_seq, and on a dropped or ended stream reloads the
 * transcript (the server ends it on a new chat or a runner restart, when
 * sequence numbers start again) and reconnects. A null id (a draft tab) has
 * an empty transcript and no load or stream; a new id aborts the old loop.
 */
export function useAssistantConversation(open: boolean, conversationId: string | null) {
  // Both are tagged with the conversation they belong to, so switching tabs
  // never shows the previous tab's transcript or error while the next loads.
  const [loaded, setLoaded] = useState<{ id: string; state: TranscriptState } | null>(null)
  const [failed, setFailed] = useState<{ id: string; err: unknown } | null>(null)
  const [generation, setGeneration] = useState(0)
  const qc = useQueryClient()

  useEffect(() => {
    if (!open || conversationId === null) return
    const id = conversationId
    const ctrl = new AbortController()
    void (async () => {
      while (!ctrl.signal.aborted) {
        let wait = RECONNECT_MS
        try {
          const view = await getAssistantConversation(id)
          if (ctrl.signal.aborted) return
          const initial = transcriptFromView(view)
          // The view holds the newest page only: keep the earlier messages already loaded, or a
          // switch back from the agent view (which pauses this loop) drops them and loses the
          // user's place in the transcript.
          setLoaded((l) => ({ id, state: l?.id === id ? keepOlder(l.state, initial) : initial }))
          setFailed(null)
          await streamAssistantEvents(
            id,
            initial.lastSeq,
            (e) => {
              setLoaded((l) => (l && l.id === id ? { id, state: applyAssistantEvent(l.state, e) } : l))
              // The strip's busy and approval markers follow the stream.
              if (e.type === 'turn_done' || e.type === 'approval_requested' || e.type === 'approval_resolved') {
                void qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY })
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
  }, [open, conversationId, generation, qc])

  /** Reloads the transcript and reconnects (after a new chat). */
  const reload = useCallback(() => setGeneration((g) => g + 1), [])

  const state =
    conversationId === null ? EMPTY_TRANSCRIPT : loaded?.id === conversationId ? loaded.state : null
  const error = failed?.id === conversationId ? failed.err : null

  /** Applies `update` to this conversation's transcript, if it is loaded. */
  const setState = useCallback(
    (update: (s: TranscriptState) => TranscriptState) =>
      setLoaded((l) => (l && l.id === conversationId ? { id: l.id, state: update(l.state) } : l)),
    [conversationId],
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
      setLoaded((l) =>
        l && l.id === conversationId && l.state.olderCursor === olderCursor
          ? { id: l.id, state: prependOlder(l.state, v) }
          : l,
      )
      setOlder((o) => (o?.id === conversationId ? null : o))
    } catch {
      setOlder({ id: conversationId, status: 'failed' })
    }
  }, [conversationId, olderCursor])

  return { state, setState, error, reload, loadOlder, olderStatus }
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
    }: {
      conversationId: string
      text: string
      context: AssistantPageContext | null
      tags: AssistantTagRef[]
    }) => sendAssistantMessage(conversationId, text, context, tags),
    onSuccess: () => qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY }),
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
    onSettled: () => qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY }),
  })
}

/** Creates (or reopens) an item's chat; the draft tab's first send does this. */
export function useCreateItemConversation() {
  return useMutation({ mutationFn: (item: AssistantItemRef) => createItemConversation(item) })
}

/** Creates a temp chat; the temp chat modal's first send does this. */
export function useCreateTempConversation() {
  return useMutation({ mutationFn: () => createTempConversation() })
}
