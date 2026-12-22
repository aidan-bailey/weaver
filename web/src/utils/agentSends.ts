// What the agent chat draws for a sent message until its turn takes its place, as pure rules over the browser's
// record, loom's `undelivered` list and the loaded turns. Spec:
// docs/superpowers/specs/2026-12-22-agent-chat-sends-stop-modes-design.md, "The message's life".
import type { Turn, Undelivered } from '@/api/loomTypes'
import type { ChatSendMode } from './sendMode'

/** How long after a message left loom's list a turns read may still be without its turn. */
export const HANDED_WAIT_MS = 5000

export type SendFailure = 'refused' | 'unanswered' | 'other'

/** A message this browser sent. */
export interface LocalSend {
  /** Made by the browser; a rehydrated send uses loom's id. */
  key: string
  text: string
  /** null: sent without a mode. */
  mode: ChatSendMode | null
  state: 'sending' | 'failed' | 'accepted'
  /** Loom's id, '' until accepted or when loom answered none. */
  id: string
  error: unknown
  /** How the POST failed; 'other' on an accepted send once loom lists it as failed. */
  failure: SendFailure | null
  /** The ids loom listed when it was sent. */
  knownIds: string[]
  /** The newest loaded turn's id when it was sent, -1 for none. */
  sinceTurn: number
  /** Loom's `queued` once the list showed it, else ''. */
  queued: string
  /** When a view first lacked its id after it was accepted, in ms. */
  leftAt: number | null
}

export interface SendsState {
  sends: LocalSend[]
  /** The ids of loom's failed entries dismissed here. */
  hidden: string[]
}

export const NO_SENDS: SendsState = { sends: [], hidden: [] }

/** One row under the transcript. */
export interface WaitingRow {
  key: string
  kind: 'sending' | 'failed' | 'waiting' | 'handed'
  text: string
  /** For 'waiting': loom's mode, or 'now' when this browser sent it as now. */
  mode: ChatSendMode | null
  /** Loom's id, '' for none. */
  id: string
  held: boolean
  /** Why the POST failed, for 'failed'. */
  error: unknown
  /** Loom's reason a waiting message failed, '' for none. */
  why: string
  retry: 'same' | 'when_finished' | null
  /** This browser sent it. */
  mine: boolean
}

/** Whether the session's loom has send modes: an older loom leaves the key out. */
export function hasSendModes(session: { undelivered?: unknown }): boolean {
  return 'undelivered' in session
}

/** A 409 is loom's refusal; no response or a 5xx may have reached loom all the same. */
export function sendFailure(err: unknown): SendFailure {
  const status = (err as { response?: { status?: number } } | null | undefined)?.response?.status
  if (status === 409) return 'refused'
  if (status === undefined || status >= 500) return 'unanswered'
  return 'other'
}

/** A new message, its POST about to go out. */
export function begin(state: SendsState, send: Pick<LocalSend, 'key' | 'text' | 'mode' | 'knownIds' | 'sinceTurn'>): SendsState {
  const added: LocalSend = { ...send, state: 'sending', id: '', error: null, failure: null, queued: '', leftAt: null }
  return { ...state, sends: [...state.sends, added] }
}

function change(state: SendsState, key: string, to: Partial<LocalSend>): SendsState {
  if (!state.sends.some((s) => s.key === key)) return state
  return { ...state, sends: state.sends.map((s) => (s.key === key ? { ...s, ...to } : s)) }
}

/**
 * The POST succeeded. A command is never listed, so its send ends here; so does one nothing could follow: on a
 * host with no transcript (`follow` false), or with no id from a loom that has modes.
 */
export function accept(
  state: SendsState,
  key: string,
  answer: { id: string; command: boolean },
  opts: { follow: boolean; modes: boolean },
): SendsState {
  if (answer.command || !opts.follow || (answer.id === '' && opts.modes)) return drop(state, key)
  return change(state, key, { state: 'accepted', id: answer.id })
}

export function fail(state: SendsState, key: string, error: unknown): SendsState {
  return change(state, key, { state: 'failed', error, failure: sendFailure(error) })
}

export function drop(state: SendsState, key: string): SendsState {
  if (!state.sends.some((s) => s.key === key)) return state
  return { ...state, sends: state.sends.filter((s) => s.key !== key) }
}

export function hide(state: SendsState, id: string): SendsState {
  if (state.hidden.includes(id)) return state
  return { ...state, hidden: [...state.hidden, id] }
}

/** Loom lists a `now` message as `when_finished`: it is sent held and then the turn is cut. */
function sameMode(entry: Undelivered, mode: ChatSendMode | null): boolean {
  return entry.mode === (mode === 'now' ? 'when_finished' : mode)
}

/**
 * Reads a new `undelivered` list. It notes when an accepted message is listed and when it has left, forgets one
 * that left after loom reported it failed (Claude never got it), and adopts the entry of a send whose POST got
 * no answer, so that send loses its Retry. It returns `state` itself when nothing changes.
 */
export function observe(state: SendsState, undelivered: Undelivered[] | null | undefined, now: number): SendsState {
  const listed = undelivered ?? []
  // The entries some send already has, or that were listed before one was sent.
  const seen = new Set(state.sends.flatMap((s) => [s.id, ...s.knownIds]))
  let changed = false
  const sends: LocalSend[] = []
  for (const send of state.sends) {
    let next: LocalSend | null = send
    if (send.state === 'accepted') {
      const entry = listed.find((e) => e.id === send.id)
      if (entry) {
        const failure = entry.failed ? 'other' : null
        if (send.queued !== entry.queued || send.leftAt !== null || send.failure !== failure) {
          next = { ...send, queued: entry.queued, leftAt: null, failure }
        }
      } else if (send.failure !== null) {
        next = null
      } else if (send.leftAt === null) {
        next = { ...send, leftAt: now }
      }
    } else if (send.state === 'failed' && send.failure === 'unanswered') {
      const entry = listed.find((e) => !seen.has(e.id) && e.text.trim() === send.text.trim() && sameMode(e, send.mode))
      if (entry) {
        seen.add(entry.id)
        const failure = entry.failed ? 'other' : null
        next = { ...send, state: 'accepted', id: entry.id, queued: entry.queued, error: null, failure }
      }
    }
    changed ||= next !== send
    if (next) sends.push(next)
  }
  return changed ? { ...state, sends } : state
}

/**
 * Whether `turn` is the message's: the person's, begun after it was sent, holding its text. Loom's turns carry no
 * message id, and several messages may land in one turn.
 */
export function carries(turn: Turn, send: Pick<LocalSend, 'text' | 'sinceTurn' | 'queued'>): boolean {
  if (turn.from !== 'you') return false
  // Times are parsed: as strings, '10:00:00.5Z' sorts before '10:00:00Z'.
  const after = send.queued === '' ? turn.id > send.sinceTurn : Date.parse(turn.at) >= Date.parse(send.queued)
  if (!after) return false
  const text = send.text.trim()
  return turn.text.includes(text) || (turn.cut && text.startsWith(turn.text))
}

export interface Settled {
  state: SendsState
  /** The `next_step` messages Claude read mid-turn, which no turn will show. */
  steered: LocalSend[]
}

/**
 * Ends the accepted sends that left loom's list: one a loaded turn carries, or, on a loom with modes, one a turns
 * read begun `HANDED_WAIT_MS` after it left (`readAt`) still doesn't. A loom without modes has no list, and every
 * message becomes a turn, so there a send waits for it.
 */
export function settle(state: SendsState, turns: Turn[], readAt: number, modes: boolean): Settled {
  const steered: LocalSend[] = []
  const sends = state.sends.filter((send) => {
    if (send.state !== 'accepted' || (modes && send.leftAt === null)) return true
    if (turns.some((turn) => carries(turn, send))) return false
    if (!modes || send.leftAt === null || readAt < send.leftAt + HANDED_WAIT_MS) return true
    if (send.mode === 'next_step') steered.push(send)
    return false
  })
  return { state: sends.length === state.sends.length ? state : { ...state, sends }, steered }
}

/**
 * The rows under the transcript: loom's entries first, then this browser's messages that loom doesn't list. A
 * message is never drawn both ways, nor beside the turn that carries it.
 */
export function rows(state: SendsState, undelivered: Undelivered[] | null | undefined, turns: Turn[]): WaitingRow[] {
  const listed = undelivered ?? []
  const waiting = listed
    .filter((entry) => !state.hidden.includes(entry.id))
    .map((entry): WaitingRow => {
      const send = state.sends.find((s) => s.id === entry.id)
      const why = entry.failed ?? ''
      return {
        key: send?.key ?? entry.id,
        kind: 'waiting',
        text: entry.text,
        mode: send?.mode === 'now' ? 'now' : entry.mode || null,
        id: entry.id,
        held: entry.held,
        error: null,
        why,
        retry: why !== '' && send ? 'same' : null,
        mine: send !== undefined,
      }
    })
  const local = state.sends.flatMap((send): WaitingRow[] => {
    const row = {
      key: send.key,
      text: send.text,
      mode: send.mode,
      id: send.id,
      held: false,
      error: null,
      why: '',
      retry: null,
      mine: true,
    }
    switch (send.state) {
      case 'sending':
        return [{ ...row, kind: 'sending' }]
      case 'failed': {
        // Every session takes when_finished, so that is what a refusal of another mode offers.
        const other = send.failure === 'refused' && send.mode !== null && send.mode !== 'when_finished'
        return [{ ...row, kind: 'failed', error: send.error, retry: other ? 'when_finished' : 'same' }]
      }
      case 'accepted': {
        const drawn = listed.some((e) => e.id === send.id) || turns.some((turn) => carries(turn, send))
        return drawn ? [] : [{ ...row, kind: 'handed' }]
      }
    }
  })
  return [...waiting, ...local]
}
