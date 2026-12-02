import { useCallback, useEffect, useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import {
  answerAssistantApproval,
  getAssistantConversation,
  getAssistantStatus,
  newAssistantChat,
  sendAssistantMessage,
  streamAssistantEvents,
} from '@/api/assistant'
import type { AssistantPageContext } from '@/api/assistantTypes'
import { applyAssistantEvent, transcriptFromView, type TranscriptState } from '@/utils/assistantTranscript'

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

function pause(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    const t = setTimeout(resolve, ms)
    signal.addEventListener('abort', () => {
      clearTimeout(t)
      resolve()
    }, { once: true })
  })
}

/**
 * The conversation while the panel is open: loads the transcript, streams
 * events after its last_seq, and on a dropped or ended stream reloads the
 * transcript (the server ends it on a new chat or a runner restart, when
 * sequence numbers start again) and reconnects.
 */
export function useAssistantConversation(open: boolean) {
  const [state, setState] = useState<TranscriptState | null>(null)
  const [error, setError] = useState<unknown>(null)
  const [generation, setGeneration] = useState(0)

  useEffect(() => {
    if (!open) return
    const ctrl = new AbortController()
    void (async () => {
      while (!ctrl.signal.aborted) {
        let wait = RECONNECT_MS
        try {
          const view = await getAssistantConversation()
          if (ctrl.signal.aborted) return
          const loaded = transcriptFromView(view)
          setState(loaded)
          setError(null)
          await streamAssistantEvents(
            loaded.lastSeq,
            (e) => setState((s) => (s ? applyAssistantEvent(s, e) : s)),
            ctrl.signal,
          )
        } catch (err) {
          if (ctrl.signal.aborted) return
          setError(err)
          wait = RETRY_MS
        }
        await pause(wait, ctrl.signal)
      }
    })()
    return () => ctrl.abort()
  }, [open, generation])

  /** Reloads the transcript and reconnects (after a new chat). */
  const reload = useCallback(() => setGeneration((g) => g + 1), [])
  return { state, setState, error, reload }
}

export function useSendAssistantMessage() {
  return useMutation({
    mutationFn: ({ text, context }: { text: string; context: AssistantPageContext | null }) =>
      sendAssistantMessage(text, context),
  })
}

export function useAnswerAssistantApproval() {
  return useMutation({
    mutationFn: ({ id, allow, forChat }: { id: string; allow: boolean; forChat: boolean }) =>
      answerAssistantApproval(id, allow, forChat),
  })
}

export function useNewAssistantChat() {
  return useMutation({ mutationFn: newAssistantChat })
}
