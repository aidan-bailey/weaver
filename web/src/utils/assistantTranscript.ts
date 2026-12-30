import type {
  AssistantConversationView,
  AssistantEvent,
  AssistantInvokedSkill,
  AssistantMessage,
  AssistantRunningTool,
  AssistantRunRef,
  AssistantSendAnswer,
  AssistantStoredPick,
  AssistantStoredTag,
  AssistantWaitingMessage,
} from '@/api/assistantTypes'
import { listWaiting, sameText } from './assistantWaiting'
import type { ChatSendMode } from './sendMode'

export interface TranscriptItem {
  key: string
  role: 'user' | 'assistant' | 'tool' | 'approval' | 'error'
  text?: string
  tool?: string
  summary?: string
  isError?: boolean
  approvalId?: string
  outcome?: string
  code?: string
  pending?: boolean
  /** The tool call's input, on an approval item. */
  input?: unknown
  /** The skill a user message invoked. */
  skill?: AssistantInvokedSkill
  /** The @ tags a user message carried; their labels in the text become links. */
  tags?: AssistantStoredTag[]
  /** The screen picks a user message carried, drawn as chips under its text. */
  picks?: AssistantStoredPick[]
  /** On an approval: the unattended rule of a transition action's run decided it, so it never shows buttons. */
  auto?: boolean
  /** Why the rule refused the call (a key under assistant.autoApproval.reasons); empty when it allowed it. */
  reason?: string
  reasonParams?: Record<string, string>
  /** The run a user message started. */
  run?: AssistantRunRef
  /** On an assistant item: the reply was stopped. Its text is what came so far, maybe none. */
  stopped?: boolean
}

export interface TranscriptState {
  items: TranscriptItem[]
  partial: string
  turnInFlight: boolean
  lastSeq: number
  /** The tool calls that have started and not finished, in start order. */
  tools: AssistantRunningTool[]
  /** The messages the server keeps until the assistant takes them in, in order. */
  waiting: AssistantWaitingMessage[]
  /** Whether the chat takes a message, or a stop, while a turn runs. */
  canSteer: boolean
  /** The cursor for the messages before the first item, when there are more. */
  olderCursor?: string
  /** The last end of a turn that was streamed here (`turnEnd`), so a stop can tell its own turn's end. */
  lastEnd?: string
}

/** A chat with nothing said in it, or nothing read of it yet. */
export const EMPTY_TRANSCRIPT: TranscriptState = {
  items: [],
  partial: '',
  turnInFlight: false,
  lastSeq: 0,
  tools: [],
  waiting: [],
  canSteer: false,
}

/** An auto approval is decided from the start: allowed unless the rule gave a reason. */
function autoOutcome(outcome: string | undefined, reason: string | undefined): string {
  return outcome || (reason ? 'denied' : 'allowed')
}

/** The auto-approval fields of an approval message or event; none for an approval a person answers. */
function autoFields(c: { auto?: boolean; reason?: string; reason_params?: Record<string, string> }): Partial<TranscriptItem> {
  if (!c.auto) return {}
  return { auto: true, ...(c.reason ? { reason: c.reason } : {}), ...(c.reason_params ? { reasonParams: c.reason_params } : {}) }
}

function itemFromMessage(m: AssistantMessage): TranscriptItem {
  const c = m.content
  const base: TranscriptItem = { key: m.id, role: m.role }
  switch (m.role) {
    case 'user':
      return {
        ...base,
        text: c.text ?? '',
        ...(c.skill ? { skill: c.skill } : {}),
        ...(c.tags?.length ? { tags: c.tags } : {}),
        ...(c.picks?.length ? { picks: c.picks } : {}),
        ...(c.run ? { run: c.run } : {}),
      }
    case 'assistant':
      return { ...base, text: c.text ?? '', ...(c.interrupted ? { stopped: true } : {}) }
    case 'tool':
      return { ...base, tool: c.tool, summary: c.summary, isError: c.is_error === true }
    case 'approval':
      if (c.auto) {
        return { ...base, approvalId: c.approval_id, tool: c.tool, summary: c.summary, input: c.input, ...autoFields(c), outcome: autoOutcome(c.outcome, c.reason), pending: false }
      }
      return { ...base, approvalId: c.approval_id, tool: c.tool, summary: c.summary, outcome: c.outcome ?? '', pending: !c.outcome, input: c.input }
    case 'error':
      return { ...base, code: c.code }
  }
}

/** The transcript as GET /assistant/conversation returns it. */
export function transcriptFromView(v: AssistantConversationView): TranscriptState {
  const items = v.messages.map(itemFromMessage)
  const pendingIds = new Set(v.pending_approvals.map((p) => p.approval_id))
  for (const item of items) {
    // An approval whose outcome is still empty but that the runner no longer
    // waits on (the process ended) is not answerable.
    if (item.role === 'approval' && item.pending) item.pending = pendingIds.has(item.approvalId)
  }
  return {
    items,
    partial: v.partial_text,
    turnInFlight: v.turn_in_flight,
    lastSeq: v.last_seq,
    tools: v.running_tools ?? [],
    waiting: v.waiting ?? [],
    canSteer: v.can_steer === true,
    olderCursor: v.next_cursor,
  }
}

/**
 * Puts an older page (GET /assistant/conversation?before=<olderCursor>) before
 * the transcript. Its approvals are never answerable: any approval still
 * waiting is in the newest page.
 */
export function prependOlder(s: TranscriptState, v: AssistantConversationView): TranscriptState {
  const have = new Set(s.items.map((i) => i.key))
  const older = v.messages
    .filter((m) => !have.has(m.id))
    .map((m) => {
      const item = itemFromMessage(m)
      return item.role === 'approval' ? { ...item, pending: false } : item
    })
  return { ...s, items: [...older, ...s.items], olderCursor: v.next_cursor }
}

/** Whether a transcript item is the stored one: by id, or for one streamed or drawn here, whose key is not an id, by what it says. */
function isSameMessage(item: TranscriptItem, stored: TranscriptItem): boolean {
  if (item.key === stored.key) return true
  return (
    !isStored(item) &&
    item.role === stored.role &&
    (item.text ?? '') === (stored.text ?? '') &&
    item.tool === stored.tool &&
    item.approvalId === stored.approvalId &&
    item.code === stored.code &&
    item.isError === stored.isError &&
    // A tool whose start was not streamed here has no summary.
    (!item.summary || !stored.summary || item.summary === stored.summary)
  )
}

/** Where the page `fresh` starts in `prev`; -1 when that is not certain. */
function pageStart(prev: TranscriptState, fresh: TranscriptState): number {
  const byId = prev.items.findIndex((i) => i.key === fresh.items[0]?.key)
  if (byId >= 0 || !fresh.olderCursor) return byId
  // A turn longer than a page: its first message was streamed here, under a key of its own. The two must
  // line up item by item to the end, or messages missing in between would go unnoticed.
  const at = prev.items.length - fresh.items.length
  return at > 0 && fresh.items.every((i, n) => isSameMessage(prev.items[at + n], i)) ? at : -1
}

/**
 * A reloaded newest page with the earlier messages `prev` had loaded put back before it, so a reload
 * (the dock switching back to the assistant, a dropped stream) keeps what the user scrolled up to read.
 * Only when the page starts on a message `prev` holds after earlier ones, so nothing is missing in
 * between; otherwise (a new chat, more new messages than a page) the page as it is. Like
 * `prependOlder`, a kept approval is never answerable. A kept streamed message gets a key of its own,
 * since a restarted runner counts its events from the start again. A drawn send is not an earlier message:
 * the load draws it again if it is still out.
 */
export function keepOlder(prev: TranscriptState | null, fresh: TranscriptState): TranscriptState {
  const at = prev && fresh.items.length > 0 ? pageStart(prev, fresh) : -1
  if (!prev || at <= 0) return fresh
  const older = prev.items
    .slice(0, at)
    .filter((i) => !i.key.startsWith('send-'))
    .map((i) => ({
      ...i,
      key: /^ev-\d+$/.test(i.key) ? `${i.key}-before-${fresh.items[0].key}` : i.key,
      ...(i.role === 'approval' ? { pending: false } : {}),
    }))
  if (older.length === 0) return fresh
  return { ...fresh, items: [...older, ...fresh.items], olderCursor: prev.olderCursor }
}

/**
 * Applies one of the runner's streamed events; those at or before lastSeq are ignored. `receiveEvent` takes
 * every event, the API's snapshots (user_message, waiting) too, which have no sequence number.
 */
export function applyAssistantEvent(s: TranscriptState, e: AssistantEvent): TranscriptState {
  if (e.seq <= s.lastSeq) return s
  const next: TranscriptState = { ...s, lastSeq: e.seq }
  const key = `ev-${e.seq}`
  switch (e.type) {
    case 'text_delta':
      next.partial = s.partial + (e.text ?? '')
      break
    case 'text_done':
      next.partial = ''
      next.items = [...s.items, { key, role: 'assistant', text: e.text ?? '', ...(e.stopped ? { stopped: true } : {}) }]
      break
    case 'tool_started':
      if (e.tool_use_id) next.tools = [...s.tools, { tool_use_id: e.tool_use_id, tool: e.tool ?? '', summary: e.summary ?? '' }]
      break
    case 'tool_finished': {
      const summary = s.tools.find((r) => r.tool_use_id === e.tool_use_id)?.summary
      next.tools = s.tools.filter((r) => r.tool_use_id !== e.tool_use_id)
      next.items = [...s.items, { key, role: 'tool', tool: e.tool, summary, isError: e.is_error === true }]
      break
    }
    case 'approval_requested': {
      const item: TranscriptItem = e.auto
        ? { key, role: 'approval', approvalId: e.approval_id, tool: e.tool, summary: e.summary, input: e.input, ...autoFields(e), outcome: autoOutcome(e.outcome, e.reason), pending: false }
        : { key, role: 'approval', approvalId: e.approval_id, tool: e.tool, summary: e.summary, input: e.input, outcome: '', pending: true }
      next.items = [...s.items, item]
      break
    }
    case 'approval_resolved':
      // An auto approval already holds its decided outcome; the resolved event's own, when it names one, wins.
      next.items = s.items.map((i) =>
        i.role === 'approval' && i.approvalId === e.approval_id ? { ...i, outcome: e.outcome || i.outcome || '', pending: false } : i,
      )
      break
    case 'error':
      next.items = [...s.items, { key, role: 'error', code: e.code }]
      break
    case 'turn_done':
    case 'idle':
    case 'process_exited':
      // The turn is over either way; with `busy` the process goes on to another.
      next.turnInFlight = e.busy === true
      next.lastEnd = turnEnd(e)
      next.partial = ''
      next.tools = []
      next.items = s.items.map((i) => (i.role === 'approval' && i.pending ? { ...i, pending: false } : i))
      break
  }
  return next
}

/** Whether an approval waits for the user's answer. */
export function waitsForApproval(s: TranscriptState): boolean {
  return s.items.some((i) => i.role === 'approval' && i.pending)
}

/** What tells one end of a turn from another: with the time, since a restarted runner counts its events from the start. */
function turnEnd(e: AssistantEvent): string {
  return `${e.seq} ${e.at}`
}

/**
 * Whether to read `chat`'s view again after `e`: the process became free, and the chat could not be
 * steered when it was read, which may have been because of what just ended (a run). `done` names the
 * turn ends already followed by a read. The list with this one comes back, or null for no read: a turn
 * end the view does not count in its last_seq (a crash's) is streamed again after each read, and would
 * otherwise be followed by reads without end.
 */
export function rereadAfter(s: TranscriptState, chat: string, e: AssistantEvent, done: string[]): string[] | null {
  if ((e.type !== 'turn_done' && e.type !== 'idle') || e.busy || s.canSteer) return null
  const end = `${chat} ${turnEnd(e)}`
  return done.includes(end) ? null : [...done, end]
}

/** Whether an item's key is a stored message's id, not one made here for a streamed event or a send. */
export function isStored(item: TranscriptItem): boolean {
  return !/^(ev|send)-/.test(item.key)
}

/** The id of the newest stored message among `items`; empty when there is none. Stored ids are UUIDv7, which sort by time. */
export function newestStoredId(items: TranscriptItem[]): string {
  return items.reduce((max, i) => (isStored(i) && i.key > max ? i.key : max), '')
}

/**
 * A message this browser sent and has not settled. The server stores a message
 * before its turn starts and takes it out again when the send fails, and a
 * reload replaces the whole transcript, so the sends live apart from it and
 * are drawn into each load that does not hold their message.
 */
export interface PendingSend {
  /** Local, and the drawn message's item key. */
  key: string
  /** The conversation it was sent to. */
  chat: string
  text: string
  tags: AssistantStoredTag[]
  /** The screen picks it carried. */
  picks?: AssistantStoredPick[]
  /** The stored message's id, once the send returned. */
  id?: string
  /** The newest stored message the transcript held when it was sent, so an earlier one with the same text is not taken for it; empty when none was loaded. */
  after: string
  /** The mode it was sent in; none for a send that is refused while a turn runs. */
  mode?: ChatSendMode | null
  /** It is drawn as a waiting row, not as a message of the transcript. */
  row?: boolean
  /** The entry of the waiting list it is taken for, by its words, until its answer or its announcement tells. */
  waitingId?: string
  /** It was drawn as a message before it was taken for that entry. */
  bubble?: boolean
  /** The waiting messages it is not: those listed when it was sent, those that proved to be another send's, and one that left the list. */
  known?: string[]
}

let sendSeq = 0

/** A fresh key for a send. */
export function newSendKey(): string {
  sendSeq += 1
  return `send-${sendSeq}`
}

/** Draws a send at the end of the transcript and marks the turn in flight; a send that is a row is not drawn here. */
export function drawSend(s: TranscriptState, send: Pick<PendingSend, 'key' | 'text' | 'tags' | 'picks' | 'row'>): TranscriptState {
  if (send.row) return { ...s, turnInFlight: true }
  const item: TranscriptItem = {
    key: send.key,
    role: 'user',
    text: send.text,
    ...(send.tags.length ? { tags: send.tags } : {}),
    ...(send.picks?.length ? { picks: send.picks } : {}),
  }
  return { ...s, turnInFlight: true, items: [...s.items, item] }
}

/** What a chat still being loaded shows: its sends, or null (nothing, so the spinner) without any. */
export function unloadedTranscript(sends: PendingSend[]): TranscriptState | null {
  return sends.length > 0 ? sends.reduce(drawSend, EMPTY_TRANSCRIPT) : null
}

/**
 * A new send, its POST about to go out. `s` is its chat's transcript, null when that is not the one loaded. While a
 * turn runs that takes messages it will most likely wait, so it is a row; else it is drawn as a message. What the
 * server makes of it decides in the end (`receiveEvent`, `loadTranscript`, `acceptAnswer`).
 */
export function startSend(
  s: TranscriptState | null,
  sends: PendingSend[],
  send: Omit<PendingSend, 'id' | 'after' | 'row' | 'bubble' | 'waitingId' | 'known'>,
): { state: TranscriptState | null; sends: PendingSend[] } {
  const started: PendingSend = {
    ...send,
    after: s ? newestStoredId(s.items) : '',
    row: s !== null && s.turnInFlight && s.canSteer,
    known: s?.waiting.map((w) => w.id),
  }
  return { state: s && drawSend(s, started), sends: [...sends, started] }
}

/**
 * A user message the server announced as stored; its turn is running. `waitingId` is the waiting message it was, if it
 * was one: that entry leaves the list. The send of `chat` it was is settled: the one with its id, else the one taken
 * for that entry, or, for a message that is on no list here, the first unanswered send with its text that is taken for
 * no entry. The message takes the place of what was drawn for the send, else it goes at the end. One already shown (the
 * server may announce it twice) is not added again, but its turn runs all the same: an announcement comes again only to
 * a tab that has nothing of what followed it, so the turn's end is still to come. A run's turn can't be steered, which
 * the chat's view may be too old to say; `rereadAfter` has it read again at the end.
 */
export function adoptUserMessage(
  s: TranscriptState,
  sends: PendingSend[],
  chat: string,
  m: AssistantMessage,
  waitingId?: string,
): { state: TranscriptState; sends: PendingSend[] } {
  const shown = s.items.some((i) => i.key === m.id)
  const item = itemFromMessage(m)
  const running: TranscriptState = { ...s, turnInFlight: true, ...(item.run ? { canSteer: false } : {}) }
  if (shown && waitingId === undefined) return { state: running, sends }
  const mine = sends.filter((x) => x.chat === chat)
  const entry = s.waiting.find((w) => w.id === waitingId)
  const named =
    mine.find((x) => x.id === m.id) ?? mine.find((x) => x.id === undefined && x.waitingId !== undefined && x.waitingId === waitingId)
  // An entry on the list that no send was taken for is another tab's, or a retry.
  const byText = () =>
    mine.find(
      (x) => x.id === undefined && x.waitingId === undefined && sameText(x, m.content.text) && !(waitingId && x.known?.includes(waitingId)),
    )
  const send = named ?? (shown || entry ? undefined : byText())
  const rest = send ? sends.filter((x) => x !== send) : sends
  const waiting = entry ? s.waiting.filter((w) => w !== entry) : s.waiting
  if (shown) return { state: { ...running, waiting }, sends: rest }
  const drawn = send !== undefined && s.items.some((i) => i.key === send.key)
  const items = drawn ? s.items.map((i) => (i.key === send.key ? item : i)) : [...s.items, item]
  return { state: { ...running, items, waiting }, sends: rest }
}

/** One streamed event of `chat`, for a tab that may have sends out to it. The API's snapshots may come twice. */
export function receiveEvent(
  s: TranscriptState,
  sends: PendingSend[],
  chat: string,
  e: AssistantEvent,
): { state: TranscriptState; sends: PendingSend[] } {
  if (e.type === 'user_message' && e.message) return adoptUserMessage(s, sends, chat, e.message, e.waiting_id)
  if (e.type === 'waiting') {
    const next = listWaiting(s, sends, chat, e.waiting ?? [])
    const undrawn = next.sends.filter((x) => x.chat === chat && !x.row && !s.items.some((i) => i.key === x.key))
    return { state: { ...withUnconfirmed(next.state, undrawn).state, turnInFlight: e.busy === true }, sends: next.sends }
  }
  return { state: applyAssistantEvent(s, e), sends }
}

/** The stored message among `items` that a send with no answer may be: a later one than those before it, with its text. */
function storedAs(items: TranscriptItem[], send: PendingSend, taken: Set<string | undefined>): TranscriptItem | undefined {
  return items.find((i) => i.role === 'user' && isStored(i) && i.key > send.after && !taken.has(i.key) && sameText(send, i.text))
}

/**
 * A freshly loaded transcript with the sends it does not hold drawn at its
 * end, so the reply streams in below them. `held` names the sends whose stored
 * message the load holds or has passed: they are confirmed and can go. A
 * confirmed send is matched by its id: a load is the newest page by id, so one
 * with a later message was read after the send was stored, and the send is on
 * the page or above it (a long turn pushed it off). A send with no id yet may
 * be stored already: it is not drawn beside a message newer than itself with
 * its text, but stays in the list, since only its answer settles it. A send
 * that is a row is not looked at.
 */
export function withUnconfirmed(loaded: TranscriptState, sends: PendingSend[]): { state: TranscriptState; held: string[] } {
  const ids = new Set(loaded.items.map((i) => i.key))
  const newest = newestStoredId(loaded.items)
  const taken = new Set(sends.map((x) => x.id))
  const held: string[] = []
  let state = loaded
  for (const send of sends) {
    if (send.row) continue
    if (send.id !== undefined) {
      if (ids.has(send.id) || send.id < newest) held.push(send.key)
      else state = drawSend(state, send)
      continue
    }
    const stored = storedAs(loaded.items, send, taken)
    if (stored) taken.add(stored.key)
    else state = drawSend(state, send)
  }
  return { state, held }
}

/** The keys of `chat`'s sends that have their answer. Read them before asking for a view: see `loadTranscript`. */
export function answeredSends(sends: PendingSend[], chat: string): string[] {
  return sends.filter((x) => x.chat === chat && x.id !== undefined).map((x) => x.key)
}

/** A send that was answered with a waiting message, as it was before its answer. */
export interface AcceptedSend {
  send: PendingSend
  entry: AssistantWaitingMessage
}

/** `entry` on the list, where the server puts a new one: a `now` message first, any other last. */
function withEntry(waiting: AssistantWaitingMessage[], entry: AssistantWaitingMessage): AssistantWaitingMessage[] {
  if (waiting.some((w) => w.id === entry.id)) return waiting
  return entry.mode === 'now' ? [entry, ...waiting] : [...waiting, entry]
}

/**
 * The view's waiting list, with the messages accepted while the view was read that it is too old to have. One listed
 * before its answer, or stored by now (known by its text), is not missing: it was read or taken back.
 */
function waitingWith(page: TranscriptState, accepted: AcceptedSend[], chat: string): AssistantWaitingMessage[] {
  const taken = new Set<string | undefined>()
  return accepted.reduce((list, { send, entry }) => {
    if (send.chat !== chat || send.waitingId === entry.id || send.known?.includes(entry.id)) return list
    const stored = storedAs(page.items, send, taken)
    if (!stored) return withEntry(list, entry)
    taken.add(stored.key)
    return list
  }, page.waiting)
}

/** The row sends whose message the page already holds are rows no more: nothing draws them until their answer. */
function unrowStored(page: TranscriptState, sends: PendingSend[]): PendingSend[] {
  const taken = new Set(sends.map((x) => x.id))
  return sends.map((x) => {
    if (x.row && x.id !== undefined && page.items.some((i) => i.key === x.id)) return { ...x, row: false }
    const stored = x.row && x.id === undefined && x.waitingId === undefined ? storedAs(page.items, x, taken) : undefined
    if (!stored) return x
    taken.add(stored.key)
    return { ...x, row: false }
  })
}

/**
 * `chat`'s transcript from a view just read, with the earlier messages `prev` holds of it and the
 * sends the view lacks, and the sends still to settle. `answered` names the sends that had their
 * answer before the view was asked for. They are settled whatever it holds: their messages were
 * stored by then, so one it lacks is above the page, or the chat was emptied since. `accepted` holds
 * the sends answered with a waiting message since the view was asked for: they are listed no more, and
 * the view may not have their messages yet.
 */
export function loadTranscript(
  prev: TranscriptState | null,
  view: AssistantConversationView,
  sends: PendingSend[],
  chat: string,
  answered: string[],
  accepted: AcceptedSend[] = [],
): { state: TranscriptState; sends: PendingSend[] } {
  const page = transcriptFromView(view)
  const listed = listWaiting(
    page,
    sends.filter((x) => x.chat === chat && !answered.includes(x.key)),
    chat,
    waitingWith(page, accepted, chat),
  )
  const mine = unrowStored(page, listed.sends)
  // A kept message is older than the whole page, so the page alone settles what is held.
  const held = new Set(withUnconfirmed(page, mine).held)
  const left = new Map(mine.filter((x) => !held.has(x.key)).map((x) => [x.key, x]))
  const next = sends.flatMap((x) => (x.chat === chat ? (left.get(x.key) ?? []) : x))
  return {
    state: { ...withUnconfirmed(keepOlder(prev, listed.state), mine).state, lastEnd: prev?.lastEnd },
    sends: next.length === sends.length && next.every((x, n) => x === sends[n]) ? sends : next,
  }
}

/**
 * The send `key` came back stored as `messageId`. `s` is its chat's transcript, null when that is not
 * the one loaded. A transcript that already holds the message (it was read after the store) loses the
 * drawn copy, and the send is settled. One that shows neither (an older message with the same text was
 * taken for it) gets it drawn. Until its announcement or a load settles it, the send stays listed with
 * its id. Nothing changes when the announcement settled it first. A send that was a row becomes a
 * message: the turn had ended when the server got it.
 */
export function answerSend(
  s: TranscriptState | null,
  sends: PendingSend[],
  key: string,
  messageId: string,
): { state: TranscriptState | null; sends: PendingSend[] } {
  const send = sends.find((x) => x.key === key)
  if (!send) return { state: s, sends }
  if (s?.items.some((i) => i.key === messageId)) {
    return { state: { ...s, items: s.items.filter((i) => i.key !== key) }, sends: sends.filter((x) => x !== send) }
  }
  const stored: PendingSend = { ...send, id: messageId, row: undefined, bubble: undefined, waitingId: undefined }
  const shown = s === null || s.items.some((i) => i.key === key)
  return { state: shown ? s : drawSend(s, stored), sends: sends.map((x) => (x === send ? stored : x)) }
}

/**
 * The send `key` was answered. With a stored message it is as `answerSend` says, and an entry it was taken for stays:
 * it is another's. Only a `now` message can be stored after it waited (its stop ended the process), so one taken for an
 * entry stays that row until its announcement, a moment later, says whether it was. With a waiting message the send is
 * settled: the list has the message from here on, added now when it was not listed yet. A send that is not shown was
 * read already, and one whose entry left the list was taken back: they add nothing. Nothing changes when an event or a
 * load settled it first.
 */
export function acceptAnswer(
  s: TranscriptState | null,
  sends: PendingSend[],
  key: string,
  answer: AssistantSendAnswer,
): { state: TranscriptState | null; sends: PendingSend[] } {
  const send = sends.find((x) => x.key === key)
  if (!send) return { state: s, sends }
  if ('message' in answer) {
    const { id } = answer.message
    if (s && send.waitingId !== undefined && send.mode === 'now' && !s.items.some((i) => i.key === id)) {
      return { state: s, sends: sends.map((x) => (x === send ? { ...x, id } : x)) }
    }
    return answerSend(s, sends, key, id)
  }
  const { waiting: entry } = answer
  const rest = sends
    .filter((x) => x !== send)
    .map((x): PendingSend => {
      if (x.chat !== send.chat || x.id !== undefined) return x
      // An equal send that was given this one's entry takes the one this was given, if any.
      const waitingId = x.waitingId === entry.id ? send.waitingId : x.waitingId
      return { ...x, waitingId, known: [...(x.known ?? []), entry.id] }
    })
  if (s === null) return { state: s, sends: rest }
  const shown = !send.known?.includes(entry.id) && (send.row === true || s.items.some((i) => i.key === key))
  return {
    state: {
      ...s,
      items: s.items.filter((i) => i.key !== key),
      waiting: shown ? withEntry(s.waiting, entry) : s.waiting,
    },
    sends: rest,
  }
}

/** The last user message with its tags, which Retry sends again; null when there is none. */
export function lastUserTurn(items: TranscriptItem[]): { text: string; tags: AssistantStoredTag[] } | null {
  for (let i = items.length - 1; i >= 0; i--) {
    if (items[i].role === 'user') return { text: items[i].text ?? '', tags: items[i].tags ?? [] }
  }
  return null
}
