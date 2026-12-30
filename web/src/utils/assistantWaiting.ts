// The messages an assistant chat keeps until the assistant reads them, as pure rules over the server's list and this
// browser's sends. The list is the truth for every message on it; a send stands in for its message only until the list,
// the transcript or the answer has it. `assistantTranscript.ts` keeps the two together as events, views and answers come.
import type { TFunction } from 'i18next'
import type { AssistantWaitingMessage } from '@/api/assistantTypes'
import { getErrorKey, getLocalizedError } from './apiError'
import type { PendingSend, TranscriptState } from './assistantTranscript'
import type { WaitingRow } from './waitingRow'

/** Whether a message the server has is the send's by its text, which the server trims. */
export function sameText(send: Pick<PendingSend, 'text'>, text: string | undefined): boolean {
  return send.text.trim() === (text ?? '').trim()
}

/**
 * The sends without an answer that the list already holds, as entry ids by send key. A send keeps the entry it was
 * given (`waitingId`); another takes the first with its text and mode that no other send has and that was not there
 * before it (`known`). An entry goes to one send.
 */
function claims(waiting: AssistantWaitingMessage[], sends: PendingSend[]): Map<string, string> {
  const taken = new Set(sends.map((x) => x.waitingId))
  const claimed = new Map<string, string>()
  for (const send of sends) {
    if (send.id !== undefined) continue
    const entry = waiting.find((w) =>
      send.waitingId !== undefined
        ? w.id === send.waitingId
        : !taken.has(w.id) && w.mode === send.mode && sameText(send, w.text) && !send.known?.includes(w.id),
    )
    if (!entry) continue
    taken.add(entry.id)
    claimed.set(send.key, entry.id)
  }
  return claimed
}

/**
 * The server's list as it is now. Each of `chat`'s sends that it holds becomes that entry, also one drawn as a
 * message because no turn seemed to run, and one whose entry has left the list is settled: it was read, or taken back.
 */
export function listWaiting(
  s: TranscriptState,
  sends: PendingSend[],
  chat: string,
  waiting: AssistantWaitingMessage[],
): { state: TranscriptState; sends: PendingSend[] } {
  const claimed = claims(waiting, sends.filter((x) => x.chat === chat))
  const left = (x: PendingSend) => x.chat === chat && x.id === undefined && x.waitingId !== undefined && !claimed.has(x.key)
  return {
    state: { ...s, waiting, items: claimed.size > 0 ? s.items.filter((i) => !claimed.has(i.key)) : s.items },
    sends: sends
      .filter((x) => !left(x))
      .map((x) => (claimed.has(x.key) ? { ...x, row: true, waitingId: claimed.get(x.key) } : x)),
  }
}

/**
 * The rows under a chat's transcript: the server's list in its order, then the sends (all of this chat) it does not
 * hold yet. `approvalWaits` is whether an approval waits for its answer, and `endedText` why a failed message was not
 * delivered.
 */
export function assistantWaitingRows(
  waiting: AssistantWaitingMessage[],
  sends: PendingSend[],
  approvalWaits: boolean,
  endedText: string,
): WaitingRow[] {
  const claimed = claims(waiting, sends)
  const mine = new Set(claimed.values())
  const listed = waiting.map((w): WaitingRow => {
    const failed = w.state === 'failed'
    const held = w.state === 'held'
    return {
      key: w.id,
      kind: 'waiting',
      text: w.text,
      mode: w.mode,
      id: w.id,
      held,
      error: null,
      why: failed ? endedText : '',
      retry: failed ? 'same' : null,
      mine: mine.has(w.id),
      pending: mine.has(w.id),
      ...(approvalWaits && held && w.mode === 'next_step' ? { forApproval: true } : {}),
    }
  })
  const sending = sends
    .filter((x) => x.row && x.id === undefined && !claimed.has(x.key))
    .map((x): WaitingRow => ({
      key: x.key,
      kind: 'sending',
      text: x.text,
      mode: x.mode ?? null,
      id: '',
      held: false,
      error: null,
      why: '',
      retry: null,
      mine: true,
      pending: true,
    }))
  return [...listed, ...sending]
}

/** What to say when a stop or a row's action failed; null when the message was simply read first. */
export function waitingActionError(err: unknown, t: TFunction): string | null {
  const key = getErrorKey(err)
  if (key === 'assistant_message_not_held' || key === 'assistant_message_not_waiting') return null
  return getLocalizedError(err, t, 'agent.reply.actionFailed')
}
