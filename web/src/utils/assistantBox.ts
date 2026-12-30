// What an assistant chat's message box offers at a moment, and when a stop is over, as pure rules over the transcript.
import { isStored, newestStoredId, type TranscriptItem, type TranscriptState } from './assistantTranscript'

export interface AssistantBox {
  /** The box takes nothing now, not even typing. */
  busy: boolean
  /** The send modes are offered; `idle` when every one of them sends at once. Null: a send names no mode. */
  menu: { idle: boolean } | null
  /** Stop is offered; `busy` while one is out. */
  stop: { busy: boolean } | null
}

/**
 * The box of a chat. One that takes messages mid-turn stays open, with the modes always and Stop while a turn runs;
 * any other (an older runner, a run's turn, a chat not read yet) is locked while a turn runs. `creating` is a chat
 * being made for its first message, which locks either. A send that is out changes nothing here: its own message box
 * holds the next one back until it is answered.
 */
export function assistantBox(
  chat: Pick<TranscriptState, 'canSteer' | 'turnInFlight'> | null,
  stopping: boolean,
  creating = false,
): AssistantBox {
  const runs = chat?.turnInFlight ?? false
  if (!chat?.canSteer) return { busy: runs || creating, menu: null, stop: null }
  return { busy: creating, menu: { idle: !runs }, stop: runs ? { busy: stopping } : null }
}

/** What a chat showed when its turn was stopped, to tell that turn's end from an earlier one's. */
export interface StopMark {
  lastEnd?: string
  /** The newest stored message then. */
  after: string
  /** The stopped replies shown after that one: they get a stored id with the next load. */
  streamed: number
}

export function stopMark(s: TranscriptState): StopMark {
  const after = newestStoredId(s.items)
  const at = s.items.findIndex((i) => i.key === after)
  return { lastEnd: s.lastEnd, after, streamed: s.items.slice(at + 1).filter((i) => i.stopped).length }
}

/**
 * Whether the turn that was stopped at `mark` is over: its end was streamed, no turn runs, or a load, which may have
 * passed the end, holds the reply the stop left. The interrupt's own answer does not say: it can come before the end is
 * read, and a second Stop in that moment would cut the next message's turn.
 */
export function stopEnded(mark: StopMark, s: TranscriptState): boolean {
  if (!s.turnInFlight) return true
  if (s.lastEnd !== undefined && s.lastEnd !== mark.lastEnd) return true
  const left = (i: TranscriptItem) => i.stopped === true && isStored(i) && i.key > mark.after
  return s.items.filter(left).length > mark.streamed
}

/**
 * What Escape does in the temp chat when nothing in its box took it (the focus is elsewhere in the dialog): it stops a
 * reply that can be stopped, and closes the dialog, which deletes the chat, only with none. A held key repeats past the
 * end of the reply it stopped, so a repeat does nothing, nor does the Escape that ends an IME composition.
 */
export function escapeAction(
  stop: { busy: boolean } | null | undefined,
  key: { repeat: boolean; isComposing: boolean },
): 'stop' | 'close' | null {
  if (key.repeat || key.isComposing) return null
  if (!stop) return 'close'
  return stop.busy ? null : 'stop'
}
