// The waiting messages of an assistant chat, what a person can do with one, and Stop. The rows are the server's list,
// so nothing here changes them: the chat's stream says what came of an action, or a new read of the chat does.
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useQueryClient } from '@tanstack/react-query'
import { cancelWaitingMessage, interruptAssistant, retryWaitingMessage, sendWaitingNow } from '@/api/assistant'
import type { WaitingRowActions } from '@/components/chat/WaitingRows'
import { ASSISTANT_TABS_KEY } from '@/hooks/useAssistant'
import { noticeOver, rowNotice, stopEnded, stopMark, type NoticeSubject, type StopMark } from '@/utils/assistantBox'
import { waitsForApproval, type PendingSend, type TranscriptState } from '@/utils/assistantTranscript'
import { assistantWaitingRows, waitingActionError } from '@/utils/assistantWaiting'
import type { WaitingRow } from '@/utils/waitingRow'

export interface AssistantWaiting {
  /** The messages not read yet, for `WaitingRows`; the same array while the chat is unchanged. */
  rows: WaitingRow[]
  stop: () => void
  /** A stop is still out: its call, or the end of the turn it stopped. */
  stopping: boolean
  /** Why the last stop or action failed, shown under the box while it holds (`noticeOver`). */
  notice: string | null
  /** Takes the notice away, as a new message does. */
  clearNotice: () => void
  /** The key of the row an action is out for. */
  acting: string | null
  actions: WaitingRowActions
}

/** A stop of a chat's turn. Its call is `answered` when the turn was stopped, and its end may still have to be read. */
interface Stop {
  mark: StopMark
  answered: boolean
}

/** `stops` without `chat`'s, if that is still `stop`. */
function without(stops: Record<string, Stop>, chat: string, stop: Stop): Record<string, Stop> {
  if (stops[chat] !== stop) return stops
  return Object.fromEntries(Object.entries(stops).filter(([id]) => id !== chat))
}

/** The key `out` holds a chat's stop under, beside the ids of its waiting messages. */
const STOP = 'stop'

/**
 * `state` and `sends` are what `useAssistantConversation` has of the chat; `reload` reads it again, for when what it
 * shows proved to be out of date.
 */
export function useAssistantWaiting(
  conversationId: string | null,
  state: TranscriptState | null,
  sends: PendingSend[],
  reload: () => void,
): AssistantWaiting {
  const { t } = useTranslation()
  const qc = useQueryClient()
  // Each is tagged with its chat: the pane stays mounted while the user goes from one to another.
  const [stops, setStops] = useState<Record<string, Stop>>({})
  const [acting, setActing] = useState<{ chat: string; key: string } | null>(null)
  const [notice, setNotice] = useState<{ chat: string; text: string; about: NoticeSubject } | null>(null)
  // The calls that are out, by chat and message, so a double click makes one.
  const out = useRef(new Set<string>())
  // The chat on screen as it is now, for a call that ends after the render it was made in.
  const current = useRef({ chat: conversationId, state })
  useEffect(() => {
    current.current = { chat: conversationId, state }
  }, [conversationId, state])

  const rows = useMemo(
    () => (state ? assistantWaitingRows(state.waiting, sends, waitsForApproval(state), t('assistant.waiting.ended')) : []),
    [state, sends, t],
  )

  const lastStop = conversationId === null ? undefined : stops[conversationId]
  const stopOver = lastStop !== undefined && lastStop.answered && state !== null && stopEnded(lastStop.mark, state)
  const stopping = lastStop !== undefined && !stopOver
  // Forgotten once over, or it would hold a later turn's Stop back when the chat is read afresh.
  useEffect(() => {
    if (stopOver && conversationId !== null) setStops((l) => without(l, conversationId, lastStop))
  }, [stopOver, conversationId, lastStop])

  const outdated = notice !== null && notice.chat === conversationId && noticeOver(notice.about, state)
  // Taken away for good, or it would be back with a message that comes to stand as it did.
  useEffect(() => {
    if (outdated) setNotice((now) => (now === notice ? null : now))
  }, [outdated, notice])

  /** Reads `chat` again, unless the user has gone to another since: `reload` is of the chat on screen. */
  function reloadIfShown(chat: string): void {
    if (current.current.chat === chat) reload()
  }

  /**
   * Makes one call at a time for `what`, and `mark`s it as out. One that failed reloads the chat, since that is not as
   * it is shown: a retry's message may have been stored and taken out again. `about` says what its notice is about.
   */
  async function call(
    what: string,
    mark: (chat: string, on: boolean) => void,
    make: (chat: string) => Promise<unknown>,
    about: (chat: string) => NoticeSubject,
  ): Promise<void> {
    if (conversationId === null) return
    const chat = conversationId
    const id = `${chat} ${what}`
    if (out.current.has(id)) return
    out.current.add(id)
    mark(chat, true)
    setNotice(null)
    try {
      await make(chat)
    } catch (err: unknown) {
      const text = waitingActionError(err, t)
      if (text !== null) setNotice({ chat, text, about: about(chat) })
      reloadIfShown(chat)
    }
    out.current.delete(id)
    mark(chat, false)
  }

  function stop(): void {
    if (state === null || stopping) return
    const out: Stop = { mark: stopMark(state), answered: false }
    let stopped = false
    const mark = (chat: string, on: boolean) =>
      setStops((l) => (on ? { ...l, [chat]: out } : stopped ? { ...l, [chat]: { ...out, answered: true } } : without(l, chat, out)))
    void call(STOP, mark, async (chat) => {
      stopped = await interruptAssistant(chat)
      // Nothing ran: the chat shows a turn that is over.
      if (!stopped) reloadIfShown(chat)
    }, () => ({ stop: out.mark }))
  }

  function act(row: WaitingRow, make: (chat: string) => Promise<unknown>): void {
    if (state === null) return
    const mark = (chat: string, on: boolean) =>
      setActing((now) => (on ? { chat, key: row.key } : now?.chat === chat && now.key === row.key ? null : now))
    // As the row stands when the call fails; once another chat is shown, as it stood at the click.
    const about = (chat: string) => rowNotice((current.current.chat === chat && current.current.state) || state, row.id)
    void call(row.id, mark, make, about)
  }

  const cancel = (row: WaitingRow) => act(row, (chat) => cancelWaitingMessage(chat, row.id))

  return {
    rows,
    stop,
    stopping,
    notice: notice !== null && notice.chat === conversationId && !outdated ? notice.text : null,
    clearNotice: () => setNotice(null),
    acting: acting !== null && acting.chat === conversationId ? acting.key : null,
    actions: {
      onCancel: cancel,
      onDismiss: cancel,
      onSendNow: (row) => act(row, (chat) => sendWaitingNow(chat, row.id)),
      onRetry: (row) =>
        act(row, async (chat) => {
          await retryWaitingMessage(chat, row.id)
          // It may have started a turn: the strip shows the chat as working.
          void qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY })
        }),
    },
  }
}
