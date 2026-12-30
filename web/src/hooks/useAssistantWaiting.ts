// Stop, and what a person can do with a waiting message, in an assistant chat. The rows are the server's list, so
// nothing here changes them: the chat's stream says what came of an action, or a new read of the chat does.
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useQueryClient } from '@tanstack/react-query'
import { cancelWaitingMessage, interruptAssistant, retryWaitingMessage, sendWaitingNow } from '@/api/assistant'
import type { WaitingRowActions } from '@/components/chat/WaitingRows'
import { ASSISTANT_TABS_KEY } from '@/hooks/useAssistant'
import { waitingActionError } from '@/utils/assistantWaiting'
import type { WaitingRow } from '@/utils/waitingRow'

export interface AssistantWaiting {
  stop: () => void
  /** A stop is still out. */
  stopping: boolean
  /** Why the last stop or action failed, shown under the box. */
  notice: string | null
  /** Takes the notice away, as a new message does. */
  clearNotice: () => void
  /** The key of the row an action is out for. */
  acting: string | null
  actions: WaitingRowActions
}

/** The key `out` holds a chat's stop under, beside the ids of its waiting messages. */
const STOP = 'stop'

/** `reload` reads the chat again, for when what it shows proved to be out of date. */
export function useAssistantWaiting(conversationId: string | null, reload: () => void): AssistantWaiting {
  const { t } = useTranslation()
  const qc = useQueryClient()
  // Each is tagged with its chat: the pane stays mounted while the user goes from one to another.
  const [stopping, setStopping] = useState<string | null>(null)
  const [acting, setActing] = useState<{ chat: string; key: string } | null>(null)
  const [notice, setNotice] = useState<{ chat: string; text: string } | null>(null)
  // The calls that are out, by chat and message, so a double click makes one.
  const out = useRef(new Set<string>())
  const current = useRef(conversationId)
  useEffect(() => {
    current.current = conversationId
  }, [conversationId])

  /** Reads `chat` again, unless the user has gone to another since: `reload` is of the chat on screen. */
  function reloadIfShown(chat: string): void {
    if (current.current === chat) reload()
  }

  /**
   * Makes one call at a time for `what`, and `mark`s it as out. One that failed reloads the chat, since that is not as
   * it is shown: a retry's message may have been stored and taken out again.
   */
  async function call(what: string, mark: (chat: string, on: boolean) => void, make: (chat: string) => Promise<unknown>): Promise<void> {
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
      if (text !== null) setNotice({ chat, text })
      reloadIfShown(chat)
    }
    out.current.delete(id)
    mark(chat, false)
  }

  function stop(): void {
    const mark = (chat: string, on: boolean) => setStopping((now) => (on ? chat : now === chat ? null : now))
    void call(STOP, mark, async (chat) => {
      // Nothing ran: the chat shows a turn that is over.
      if (!(await interruptAssistant(chat))) reloadIfShown(chat)
    })
  }

  function act(row: WaitingRow, make: (chat: string) => Promise<unknown>): void {
    const mark = (chat: string, on: boolean) =>
      setActing((now) => (on ? { chat, key: row.key } : now?.chat === chat && now.key === row.key ? null : now))
    void call(row.id, mark, make)
  }

  const cancel = (row: WaitingRow) => act(row, (chat) => cancelWaitingMessage(chat, row.id))

  return {
    stop,
    stopping: stopping !== null && stopping === conversationId,
    notice: notice !== null && notice.chat === conversationId ? notice.text : null,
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
