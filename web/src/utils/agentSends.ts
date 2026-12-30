// What the agent chat draws for a sent message until its turn takes its place, as pure rules over the browser's
// record, loom's `undelivered` list and the loaded turns. Spec:
// docs/superpowers/specs/2026-12-22-agent-chat-sends-stop-modes-design.md, "The message's life". A text from loom
// also holds the message's files and tags, so it is only read through `readAgentMessage`.
import type { SessionStatus, Turn, Undelivered } from '@/api/loomTypes'
import { mayStartFiles, readAgentMessage, type MessageFile, type MessagePart, type SendExtras } from './agentMessage'
import { getErrorKey } from './apiError'
import { isLoomCommand } from './loomCommands'
import type { ChatSendMode } from './sendMode'
import type { WaitingRow } from './waitingRow'

/** How long after a message left loom's list a turns read may still be without its turn. */
export const HANDED_WAIT_MS = 5000

/**
 * How far the browser's clock may run ahead of loom's, plus how long loom's taking a message may lag the browser's
 * time for it, when turns are matched by that time.
 */
const CLOCK_MARGIN_MS = 60_000

/** The refusals the same message meets each time it is sent. */
const NEEDS_EDIT = new Set([
  'agent_message_too_long',
  'assistant_tag_unavailable',
  'assistant_tag_invalid',
  'assistant_tags_too_many',
  'agent_attachment_unavailable',
  'agent_command_takes_no_extras',
])

export type SendFailure = 'refused' | 'unanswered' | 'other'

/** A message this browser sent. */
export interface LocalSend extends SendExtras {
  /** Made by the browser; a rehydrated send uses loom's id. */
  key: string
  /** As typed, without the blocks the API puts behind it. */
  text: string
  /** null: sent without a mode. */
  mode: ChatSendMode | null
  /** 'queued_command': a slash command loom took while a turn ran. Loom doesn't list it, so only its turn or an idle agent ends it. */
  state: 'sending' | 'failed' | 'accepted' | 'queued_command'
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
  /** When it was accepted, in ms; 0 until it is. Only a view read after that can show it left loom's list. */
  acceptedAt: number
  /** When such a view first lacked its id, in ms. */
  leftAt: number | null
  /**
   * The browser's time for it, in ms, where no turn may be known as the newest when it was sent: a send made before
   * the first page, or a restored one (when it was first stored).
   */
  sentAt?: number
}

export interface SendsState {
  sends: LocalSend[]
  /** The ids of loom's failed entries dismissed here. */
  hidden: string[]
  /** The conversation the sends' `sinceTurn`s count in, '' before the transcript has shown one. */
  conversation: string
}

export const NO_SENDS: SendsState = { sends: [], hidden: [], conversation: '' }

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
export function begin(
  state: SendsState,
  send: Pick<LocalSend, 'key' | 'text' | 'tags' | 'files' | 'mode' | 'knownIds' | 'sinceTurn' | 'sentAt'>,
): SendsState {
  const added: LocalSend = {
    ...send,
    state: 'sending',
    id: '',
    error: null,
    failure: null,
    queued: '',
    acceptedAt: 0,
    leftAt: null,
  }
  return { ...state, sends: [...state.sends, added] }
}

function change(state: SendsState, key: string, to: Partial<LocalSend>): SendsState {
  if (!state.sends.some((s) => s.key === key)) return state
  return { ...state, sends: state.sends.map((s) => (s.key === key ? { ...s, ...to } : s)) }
}

/** Whether a turn is under way, one stopped at a dialog included: a command then waits for its end. */
function turnUnderWay(status: SessionStatus | undefined): boolean {
  return status === 'Running' || status === 'Prompting'
}

/**
 * Whether a command loom took waits for a turn: one was under way when it was sent, and still is. One begun since may be
 * the command's own.
 */
export function commandWaits(sentIn: SessionStatus | undefined, answeredIn: SessionStatus | undefined): boolean {
  return turnUnderWay(sentIn) && turnUnderWay(answeredIn)
}

/**
 * The POST succeeded. A command's send ends here, unless it waits for a turn (`waits`); so does one of a message
 * cancelled while the POST was out, and one nothing could follow: on a host with no transcript (`follow` false), or
 * with no id from a loom that has modes. The id is this send's: a failed one that adopted its entry while the POST was
 * out is dropped.
 */
export function accept(
  state: SendsState,
  key: string,
  answer: { id: string; command: boolean },
  opts: { follow: boolean; modes: boolean; waits?: boolean },
  now: number,
): SendsState {
  const others = answer.id === '' ? [] : state.sends.filter((s) => s.key !== key && s.id === answer.id)
  const own = others.reduce((held, other) => drop(held, other.key), state)
  const unfollowable = !opts.follow || (answer.id === '' && opts.modes)
  if (answer.command && opts.follow && opts.waits) {
    return change(own, key, { state: 'queued_command', id: answer.id, acceptedAt: now })
  }
  if (answer.command || unfollowable || own.hidden.includes(answer.id)) return drop(own, key)
  return change(own, key, { state: 'accepted', id: answer.id, acceptedAt: now })
}

export function fail(state: SendsState, key: string, error: unknown): SendsState {
  return change(state, key, { state: 'failed', error, failure: sendFailure(error) })
}

/** Gives a send made before the transcript's first page its `sinceTurn` from that page, before its POST goes out. */
export function anchor(state: SendsState, key: string, sinceTurn: number): SendsState {
  if (!state.sends.some((s) => s.key === key && s.sinceTurn !== sinceTurn)) return state
  return change(state, key, { sinceTurn })
}

/**
 * Notes the conversation the loaded turns are of. A turn id is a place in one conversation's transcript and they
 * start again in the next (`/clear`), so in another one no `sinceTurn` means anything: each becomes -1.
 */
export function inConversation(state: SendsState, conversation: string): SendsState {
  if (conversation === '' || conversation === state.conversation) return state
  const sends = state.conversation === '' ? state.sends : state.sends.map((s) => ({ ...s, sinceTurn: -1 }))
  return { ...state, conversation, sends }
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
 * Loom cancelled the message: its send is gone, and its entry is not drawn while a view still lists it. `key` is the
 * row's: a send whose POST is out has no id to know it by.
 */
export function cancelled(state: SendsState, id: string, key: string): SendsState {
  const kept = state.sends.filter((s) => s.id !== id && s.key !== key)
  return hide(kept.length === state.sends.length ? state : { ...state, sends: kept }, id)
}

function sameFiles(a: MessageFile[], b: MessageFile[]): boolean {
  return a.length === b.length && a.every((file) => b.some((other) => other.id === file.id))
}

/**
 * Whether a text from loom's list is this one message: the typed words, and behind them only its blocks, with its files.
 * Of tags only whether there are any is compared: the API writes their labels anew. Loom never cuts a listed text.
 */
function isMessage(text: string, send: Pick<LocalSend, 'text' | 'tags' | 'files'>): boolean {
  const whole = text.trim()
  const words = send.text.trim()
  if (!whole.startsWith(words)) return false
  // Only what follows the words is read: they may hold a whole block themselves, pasted from another message.
  const rest = readAgentMessage(whole.slice(words.length))
  if (rest.length !== 1 || rest[0].said !== '') return false
  return (rest[0].tags.length > 0) === (send.tags.length > 0) && sameFiles(rest[0].files, send.files)
}

/**
 * Whether loom's entry may be the message of a send it has given no id for: not listed before it was sent, with
 * its words, files and mode, and with tags or none as it has. Loom lists a `now` message as `when_finished` (it is sent
 * held and then the turn is cut), and one sent without a mode as `when_finished` or ''. The caller leaves out the
 * entries other sends have.
 */
function mayBe(entry: Undelivered, send: LocalSend): boolean {
  const sameMode =
    send.mode === null
      ? entry.mode === 'when_finished' || entry.mode === ''
      : entry.mode === (send.mode === 'now' ? 'when_finished' : send.mode)
  return sameMode && !send.knownIds.includes(entry.id) && isMessage(entry.text, send)
}

/**
 * Makes each send whose POST got no answer the accepted send of loom's entry, once the list holds one that may be
 * it, so it loses its Retry, and marks an accepted send whose entry loom lists as failed. This is all a host with
 * no transcript reads the list for. It returns `state` itself when nothing changes.
 */
export function adopt(state: SendsState, undelivered: Undelivered[] | null | undefined, now: number): SendsState {
  const listed = undelivered ?? []
  const taken = new Set(state.sends.map((s) => s.id))
  let changed = false
  const sends = state.sends.map((send): LocalSend => {
    if (send.state === 'accepted') {
      if (send.failure !== null || !listed.some((e) => e.id === send.id && e.failed)) return send
      changed = true
      return { ...send, failure: 'other' }
    }
    if (send.state !== 'failed' || send.failure !== 'unanswered') return send
    const entry = listed.find((e) => !taken.has(e.id) && mayBe(e, send))
    if (!entry) return send
    taken.add(entry.id)
    changed = true
    const failure = entry.failed ? 'other' : null
    return { ...send, state: 'accepted', id: entry.id, queued: entry.queued, acceptedAt: now, error: null, failure }
  })
  return changed ? { ...state, sends } : state
}

/**
 * Reads the `undelivered` list of a session view that landed at `viewAt`, for a host with a transcript. It adopts
 * as `adopt` does, notes when an accepted message is listed and when it has left, and forgets one that left after
 * loom reported it failed (Claude never got it). A view read before the message was accepted may predate loom
 * having it, so its not listing the message says nothing. It returns `state` itself when nothing changes.
 */
export function observe(
  state: SendsState,
  undelivered: Undelivered[] | null | undefined,
  now: number,
  viewAt: number,
): SendsState {
  const listed = undelivered ?? []
  const held = adopt(state, listed, now)
  let changed = false
  const sends: LocalSend[] = []
  for (const send of held.sends) {
    let next: LocalSend | null = send
    if (send.state === 'accepted') {
      const entry = listed.find((e) => e.id === send.id)
      if (entry) {
        const failure = entry.failed ? 'other' : null
        if (send.queued !== entry.queued || send.leftAt !== null || send.failure !== failure) {
          next = { ...send, queued: entry.queued, leftAt: null, failure }
        }
      } else if (viewAt > send.acceptedAt) {
        if (send.failure !== null) next = null
        else if (send.leftAt === null) next = { ...send, leftAt: now }
      }
    }
    changed ||= next !== send
    if (next) sends.push(next)
  }
  return changed ? { ...held, sends } : held
}

/**
 * Ends the commands that wait once a view of the session that landed at `viewAt`, read after loom took them, shows no
 * turn under way: they ran, or the session that held them is gone.
 */
export function endCommands(state: SendsState, status: SessionStatus, viewAt: number): SendsState {
  if (turnUnderWay(status)) return state
  const sends = state.sends.filter((s) => s.state !== 'queued_command' || viewAt <= s.acceptedAt)
  return sends.length === state.sends.length ? state : { ...state, sends }
}

type Matched = Pick<LocalSend, 'sinceTurn' | 'queued' | 'sentAt'>

/**
 * The time a turn must have begun by or after to be the message's: loom's `queued`; for a message loom never listed
 * with no newest turn known from when it was sent (`sinceTurn` -1), the browser's time less the margin. Null where
 * turns are matched by `sinceTurn`.
 */
function notBefore(send: Matched): number | null {
  // Times are parsed: as strings, '10:00:00.5Z' sorts before '10:00:00Z'.
  if (send.queued !== '') return Date.parse(send.queued)
  return send.sinceTurn === -1 && send.sentAt !== undefined ? send.sentAt - CLOCK_MARGIN_MS : null
}

function begunAfter(turn: Turn, send: Matched): boolean {
  const from = notBefore(send)
  return from === null ? turn.id > send.sinceTurn : Date.parse(turn.at) >= from
}

/** Whether the reader would take the words apart: they hold a pasted block, or end as a block's opening line begins. */
function holdsMarker(words: string): boolean {
  return readAgentMessage(words, true)[0].said !== words
}

/** Whether a cut turn ends inside the message's words. Words that are whole are not the start of a longer message. */
function cutInWords(text: string, words: string): boolean {
  if (text.trim() === '') return false
  if (words.startsWith(text)) return true
  // The words behind the last block, of a turn of several messages. Read as a text that is not cut, so what is left
  // of a block's start counts as words, which the message's own then don't start with.
  const parts = readAgentMessage(text)
  const last = parts[parts.length - 1]
  if (last.files.length > 0 || last.tags.length > 0) return false
  const end = last.said + text.slice(text.trimEnd().length)
  // Behind an empty line it is the next block of the same message; Claude joins messages with one line break.
  return words.startsWith(end) && !text.endsWith(`\n\n${end}`)
}

/** Whether a line that starts at `at` is inside a block: only then does cutting the text there leave a piece of one. */
function insideBlock(text: string, at: number): boolean {
  const before = text.slice(0, at)
  return readAgentMessage(before, true).at(-1)?.said !== readAgentMessage(before).at(-1)?.said
}

/**
 * Whether a cut turn ends behind the message's words, before its file block names a file whole. The block comes first
 * behind the words, so a tag block there is another message's. Claude starts each message on a line of its own, but a
 * line of a block, as of a tag's details, starts none.
 */
function cutInFiles(text: string, words: string, files: MessageFile[]): boolean {
  const starts = [0, ...Array.from(text.matchAll(/\n/g), (match) => match.index + 1)]
  return starts.some(
    (at) => text.startsWith(words, at) && mayStartFiles(text.slice(at + words.length), files) && !insideBlock(text, at),
  )
}

/** Whether a part holds the message's file block, or what loom's cut left of it. */
function holdsFiles(part: MessagePart, files: MessageFile[]): boolean {
  if (files.every((file) => part.files.some((held) => held.id === file.id))) return true
  const cutThere = part.cut && part.tags.length === 0 && part.files.length > 0
  return cutThere && part.files.every((held) => files.some((file) => file.id === held.id))
}

/**
 * Whether `turn` is the message's: the person's, begun after it was sent, holding its files, or its words for one
 * without files. Loom's turns carry no message id, and several messages may land in one turn. A message wrongly taken
 * as carried is lost without a word, so one with files goes by its words only where its file block may have been cut
 * away.
 */
export function carries(turn: Turn, send: Pick<LocalSend, 'text' | 'files'> & Matched): boolean {
  if (turn.from !== 'you') return false
  if (!begunAfter(turn, send)) return false
  const words = send.text.trim()
  const parts = readAgentMessage(turn.text, turn.cut)
  if (send.files.length > 0) {
    if (parts.some((part) => holdsFiles(part, send.files))) return true
    return turn.cut && words !== '' && (cutInWords(turn.text, words) || cutInFiles(turn.text, words, send.files))
  }
  if (words === '') return false
  if (parts.some((part) => part.said.includes(words)) || (holdsMarker(words) && turn.text.includes(words))) return true
  return turn.cut && cutInWords(turn.text, words)
}

/** Whether loom may have the message though the POST has given no answer: a turn that carries it shows it did. */
function unanswered(send: LocalSend): boolean {
  return send.state === 'sending' || (send.state === 'failed' && send.failure === 'unanswered')
}

/** Whether the send is a command that a turn of its own may end. */
function awaitsRun(send: LocalSend): boolean {
  return send.state === 'queued_command' || (unanswered(send) && isLoomCommand(send.text))
}

/**
 * Whether `turn` may be the run of the command: it is all the turn holds, but loom writes its spaces its own way. For
 * one that got no answer the text is enough, or a turn loom doesn't mark as a command would leave it a Retry that runs
 * it twice.
 */
function mayBeRun(turn: Turn, send: LocalSend): boolean {
  if (turn.from !== 'you' || !begunAfter(turn, send)) return false
  if (send.state === 'queued_command' && !turn.command) return false
  const [ran, sent] = [turn.text, send.text].map((text) => text.trim().replace(/\s+/g, ' '))
  return ran === sent || (turn.cut && sent.startsWith(ran))
}

/** The turn each command ran as, by the send's key: the oldest that may be it, in the order sent. A turn goes to one send. */
function runs(sends: LocalSend[], turns: Turn[]): Map<string, number> {
  const ran = new Map<string, number>()
  const taken = new Set<number>()
  for (const send of sends) {
    const turn = awaitsRun(send) && turns.find((t) => !taken.has(t.id) && mayBeRun(t, send))
    if (!turn) continue
    taken.add(turn.id)
    ran.set(send.key, turn.id)
  }
  return ran
}

/**
 * Whether the loaded turns reach back to when the message was sent, so that no turn on a page not loaded can be the
 * one that carries it. `earlier` is null when there is no such page.
 */
export function reachesBack(turns: Turn[], earlier: number | null, send: Matched): boolean {
  if (earlier === null) return true
  const first = turns[0]
  if (first === undefined) return false
  const from = notBefore(send)
  return from === null ? first.id <= send.sinceTurn : Date.parse(first.at) <= from
}

/**
 * Whether Claude may have read the message with no turn to show it: a `next_step` one mid-turn, and one of any mode
 * where loom cut a turn begun after it. Claude may have merged it into that turn behind another message, whose tags'
 * details can fill all that loom keeps.
 */
function mayGoUnshown(turns: Turn[], send: LocalSend): boolean {
  return send.mode === 'next_step' || turns.some((turn) => turn.from === 'you' && turn.cut && begunAfter(turn, send))
}

export interface Settled {
  state: SendsState
  /** The messages Claude read, or may have read (`mayGoUnshown`), that no turn will show: drawn as read mid-turn. */
  steered: LocalSend[]
}

/**
 * Ends the sends whose POST failed unanswered that a loaded turn carries, and the accepted sends that left loom's
 * list: one a turn carries, or, on a loom with modes, one a turns read begun `HANDED_WAIT_MS` after it left (`readAt`) still
 * doesn't. A loom without modes has no list, and every message becomes a turn, so there a send waits for it.
 * One that may have been read with no turn to show it (`mayGoUnshown`) is steered, never dropped without a word. But
 * while its turn may be on a page not loaded (`earlier`) it is not given up until the pages reach back: marked read
 * mid-turn, it would show beside its turn once that page was loaded.
 * A command that waits ends with the turn it ran as, and is never one read mid-turn.
 * A send still out is never ended: its POST may yet be refused, and its row is what shows that.
 */
export function settle(
  state: SendsState,
  turns: Turn[],
  readAt: number,
  modes: boolean,
  earlier: number | null = null,
): Settled {
  const steered: LocalSend[] = []
  const ran = runs(state.sends, turns)
  const kept = state.sends.filter((send) => {
    const carried = () => (awaitsRun(send) ? ran.has(send.key) : turns.some((turn) => carries(turn, send)))
    if (send.state === 'sending') return true
    if (send.state === 'queued_command') return !carried()
    if (send.state !== 'accepted') return !(unanswered(send) && carried())
    if (modes && send.leftAt === null) return true
    if (carried()) return false
    if (!modes || send.leftAt === null || readAt < send.leftAt + HANDED_WAIT_MS) return true
    if (!mayGoUnshown(turns, send)) return false
    if (!reachesBack(turns, earlier, send)) return true
    steered.push(send)
    return false
  })
  // The turns that may be the run of a command and went to others stay loaded once those others are gone.
  const sends = kept.map((send) => {
    const last = awaitsRun(send) && !ran.has(send.key) && turns.filter((turn) => mayBeRun(turn, send)).at(-1)
    return last ? { ...send, sinceTurn: last.id } : send
  })
  const same = sends.length === state.sends.length && sends.every((send, i) => send === state.sends[i])
  return { state: same ? state : { ...state, sends }, steered }
}

/** When the next turns read is owed: the earliest end of a wait that no landed read has reached, else null. */
export function nextRead(sends: LocalSend[], readAt: number): number | null {
  const ends = sends.flatMap((s) => (s.state === 'accepted' && s.leftAt !== null ? [s.leftAt + HANDED_WAIT_MS] : []))
  const owed = ends.filter((end) => end > readAt)
  return owed.length === 0 ? null : Math.min(...owed)
}

/**
 * Whether a notice about waiting message `id` ('' for one about no message), said at `since`, still stands: until a
 * view of the session read after that, landed at `viewAt`, no longer lists the message.
 */
export function noticeStands(
  notice: { id: string; since: number },
  undelivered: Undelivered[] | null | undefined,
  viewAt: number,
): boolean {
  return notice.id === '' || viewAt <= notice.since || (undelivered ?? []).some((entry) => entry.id === notice.id)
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
 * message is never drawn both ways, and one loom doesn't list is never drawn beside the turn that carries it, nor
 * while that turn may be on a page not loaded (`earlier`), for a message that `settle` then keeps.
 */
export function rows(
  state: SendsState,
  undelivered: Undelivered[] | null | undefined,
  turns: Turn[],
  earlier: number | null = null,
): WaitingRow[] {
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
      const parts = readAgentMessage(entry.text)
      return {
        key: send?.key ?? entry.id,
        kind: 'waiting',
        text: parts.flatMap((part) => part.said || []).join('\n\n'),
        parts,
        mode: send?.mode === 'now' ? 'now' : entry.mode || null,
        id: entry.id,
        held: entry.held,
        error: null,
        why,
        retry: why !== '' && send ? 'same' : null,
        mine: send !== undefined,
        pending: send?.state === 'sending',
      }
    })
  const ran = runs(state.sends, turns)
  const local = state.sends.flatMap((send): WaitingRow[] => {
    if (ran.has(send.key)) return []
    if (!awaitsRun(send) && (send.state === 'accepted' || unanswered(send)) && turns.some((turn) => carries(turn, send))) return []
    const row = {
      key: send.key,
      text: send.text,
      parts: [{ said: send.text.trim(), files: send.files, tags: send.tags, details: '', cut: false }],
      mode: send.mode,
      id: send.id,
      held: false,
      error: null,
      why: '',
      retry: null,
      mine: true,
      pending: send.state === 'sending',
    }
    switch (send.state) {
      case 'sending':
        return drawnAsWaiting.has(send.key) ? [] : [{ ...row, kind: 'sending' }]
      case 'failed': {
        if (NEEDS_EDIT.has(getErrorKey(send.error) ?? '')) return [{ ...row, kind: 'failed', error: send.error, edit: true }]
        // Every session takes when_finished, so that is what a refusal of another mode offers.
        const other = send.failure === 'refused' && send.mode !== null && send.mode !== 'when_finished'
        return [{ ...row, kind: 'failed', error: send.error, retry: other ? 'when_finished' : 'same' }]
      }
      case 'queued_command':
        return [{ ...row, kind: 'command' }]
      case 'accepted': {
        const unloaded = mayGoUnshown(turns, send) && !reachesBack(turns, earlier, send)
        return unloaded || listed.some((e) => e.id === send.id) ? [] : [{ ...row, kind: 'handed' }]
      }
    }
  })
  return [...waiting, ...local]
}
