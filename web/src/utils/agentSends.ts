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
  /** The newest loaded turn's id when it was sent (`anchor` sets it for one sent before the first page), -1 for none. */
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
 * host with no transcript (`follow` false), or with no id from a loom that has modes. The id is this send's: a
 * failed one that adopted its entry while the POST was out is dropped.
 */
export function accept(
  state: SendsState,
  key: string,
  answer: { id: string; command: boolean },
  opts: { follow: boolean; modes: boolean },
): SendsState {
  const others = answer.id === '' ? [] : state.sends.filter((s) => s.key !== key && s.id === answer.id)
  const own = others.reduce((held, other) => drop(held, other.key), state)
  if (answer.command || !opts.follow || (answer.id === '' && opts.modes)) return drop(own, key)
  return change(own, key, { state: 'accepted', id: answer.id })
}

export function fail(state: SendsState, key: string, error: unknown): SendsState {
  return change(state, key, { state: 'failed', error, failure: sendFailure(error) })
}

/** Gives a send made before the transcript's first page its `sinceTurn` from that page, before its POST goes out. */
export function anchor(state: SendsState, key: string, sinceTurn: number): SendsState {
  if (!state.sends.some((s) => s.key === key && s.sinceTurn !== sinceTurn)) return state
  return change(state, key, { sinceTurn })
}

export function drop(state: SendsState, key: string): SendsState {
  if (!state.sends.some((s) => s.key === key)) return state
  return { ...state, sends: state.sends.filter((s) => s.key !== key) }
}

export function hide(state: SendsState, id: string): SendsState {
  if (state.hidden.includes(id)) return state
  return { ...state, hidden: [...state.hidden, id] }
}

/**
 * Whether loom's entry may be the message of a send it has given no id for: not listed before it was sent, with
 * its text and mode. Loom lists a `now` message as `when_finished` (it is sent held and then the turn is cut),
 * and one sent without a mode as `when_finished` or ''. The caller leaves out the entries other sends have.
 */
function mayBe(entry: Undelivered, send: LocalSend): boolean {
  const sameMode =
    send.mode === null
      ? entry.mode === 'when_finished' || entry.mode === ''
      : entry.mode === (send.mode === 'now' ? 'when_finished' : send.mode)
  return sameMode && !send.knownIds.includes(entry.id) && entry.text.trim() === send.text.trim()
}

/**
 * Reads a new `undelivered` list. It notes when an accepted message is listed and when it has left, forgets one
 * that left after loom reported it failed (Claude never got it), and adopts the entry of a send whose POST got
 * no answer, so that send loses its Retry. It returns `state` itself when nothing changes.
 */
export function observe(state: SendsState, undelivered: Undelivered[] | null | undefined, now: number): SendsState {
  const listed = undelivered ?? []
  const taken = new Set(state.sends.map((s) => s.id))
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
      const entry = listed.find((e) => !taken.has(e.id) && mayBe(e, send))
      if (entry) {
        taken.add(entry.id)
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

/** Whether loom may have the message though the POST has given no answer: a turn that carries it shows it did. */
function unanswered(send: LocalSend): boolean {
  return send.state === 'sending' || (send.state === 'failed' && send.failure === 'unanswered')
}

export interface Settled {
  state: SendsState
  /** The `next_step` messages Claude read mid-turn, which no turn will show. */
  steered: LocalSend[]
}

/**
 * Ends the sends whose POST failed unanswered that a loaded turn carries, and the accepted sends that left loom's
 * list: one a turn carries, or, on a loom with modes, one a turns read begun `HANDED_WAIT_MS` after it left (`readAt`) still
 * doesn't. A loom without modes has no list, and every message becomes a turn, so there a send waits for it.
 * A send still out is never ended: its POST may yet be refused, and its row is what shows that.
 */
export function settle(state: SendsState, turns: Turn[], readAt: number, modes: boolean): Settled {
  const steered: LocalSend[] = []
  const sends = state.sends.filter((send) => {
    const carried = () => turns.some((turn) => carries(turn, send))
    if (send.state === 'sending') return true
    if (send.state !== 'accepted') return !(unanswered(send) && carried())
    if (modes && send.leftAt === null) return true
    if (carried()) return false
    if (!modes || send.leftAt === null || readAt < send.leftAt + HANDED_WAIT_MS) return true
    if (send.mode === 'next_step') steered.push(send)
    return false
  })
  return { state: sends.length === state.sends.length ? state : { ...state, sends }, steered }
}

/**
 * The sends still out that loom already lists, by entry id: each takes the oldest entry that may be its message,
 * in the order sent. An entry goes to one send.
 */
function claims(state: SendsState, listed: Undelivered[]): Map<string, LocalSend> {
  const taken = new Set([...state.hidden, ...state.sends.map((s) => s.id)])
  const claimed = new Map<string, LocalSend>()
  for (const send of state.sends) {
    if (send.state !== 'sending') continue
    const entry = listed.find((e) => !taken.has(e.id) && mayBe(e, send))
    if (entry) {
      taken.add(entry.id)
      claimed.set(entry.id, send)
    }
  }
  return claimed
}

/**
 * The rows under the transcript: loom's entries first, then this browser's messages that loom doesn't list. A
 * message is never drawn both ways, and one loom doesn't list is never drawn beside the turn that carries it.
 */
export function rows(state: SendsState, undelivered: Undelivered[] | null | undefined, turns: Turn[]): WaitingRow[] {
  const listed = undelivered ?? []
  const claimed = claims(state, listed)
  const drawnAsWaiting = new Set(Array.from(claimed.values(), (s) => s.key))
  // An entry loom lists is drawn even when a turn carries its send: loom's list is the authority, and a text
  // match must not hide a message loom says is waiting, with its Cancel.
  const waiting = listed
    .filter((entry) => !state.hidden.includes(entry.id))
    .map((entry): WaitingRow => {
      const send = state.sends.find((s) => s.id === entry.id) ?? claimed.get(entry.id)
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
    if ((send.state === 'accepted' || unanswered(send)) && turns.some((turn) => carries(turn, send))) return []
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
        return drawnAsWaiting.has(send.key) ? [] : [{ ...row, kind: 'sending' }]
      case 'failed': {
        // Every session takes when_finished, so that is what a refusal of another mode offers.
        const other = send.failure === 'refused' && send.mode !== null && send.mode !== 'when_finished'
        return [{ ...row, kind: 'failed', error: send.error, retry: other ? 'when_finished' : 'same' }]
      }
      case 'accepted':
        return listed.some((e) => e.id === send.id) ? [] : [{ ...row, kind: 'handed' }]
    }
  })
  return [...waiting, ...local]
}
