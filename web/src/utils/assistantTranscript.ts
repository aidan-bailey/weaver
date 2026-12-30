import type {
  AssistantConversationView,
  AssistantEvent,
  AssistantInvokedSkill,
  AssistantMessage,
  AssistantRunningTool,
  AssistantRunRef,
  AssistantStoredPick,
  AssistantStoredTag,
  AssistantWaitingMessage,
} from '@/api/assistantTypes'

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
 * since a restarted runner counts its events from the start again.
 */
export function keepOlder(prev: TranscriptState | null, fresh: TranscriptState): TranscriptState {
  const at = prev && fresh.items.length > 0 ? pageStart(prev, fresh) : -1
  if (!prev || at <= 0) return fresh
  const older = prev.items.slice(0, at).map((i) => ({
    ...i,
    key: /^ev-\d+$/.test(i.key) ? `${i.key}-before-${fresh.items[0].key}` : i.key,
    ...(i.role === 'approval' ? { pending: false } : {}),
  }))
  return { ...fresh, items: [...older, ...fresh.items], olderCursor: prev.olderCursor }
}

/**
 * Applies one streamed event; events at or before lastSeq are ignored, but for the API's snapshots
 * (user_message, waiting), which have no sequence number and may come twice. A tab with sends out gives
 * a user_message to `adoptUserMessage` itself, with those sends.
 */
export function applyAssistantEvent(s: TranscriptState, e: AssistantEvent): TranscriptState {
  if (e.type === 'user_message') return e.message ? adoptUserMessage(s, [], '', e.message).state : s
  if (e.type === 'waiting') return { ...s, waiting: e.waiting ?? [], turnInFlight: e.busy === true }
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

/**
 * Whether to read `chat`'s view again after `e`: the process became free, and the chat could not be
 * steered when it was read, which may have been because of what just ended (a run). `done` names the
 * turn ends already followed by a read. The list with this one comes back, or null for no read: a turn
 * end the view does not count in its last_seq (a crash's) is streamed again after each read, and would
 * otherwise be followed by reads without end.
 */
export function rereadAfter(s: TranscriptState, chat: string, e: AssistantEvent, done: string[]): string[] | null {
  if ((e.type !== 'turn_done' && e.type !== 'idle') || e.busy || s.canSteer) return null
  // The time tells it from an event with the same number of a restarted runner, which counts from the start.
  const end = `${chat} ${e.seq} ${e.at}`
  return done.includes(end) ? null : [...done, end]
}

/** Whether an item's key is a stored message's id, not one made here for a streamed event or a send. */
function isStored(item: TranscriptItem): boolean {
  return !/^(ev|send)-/.test(item.key)
}

/** The id of the newest stored message among `items`; empty when there is none. Stored ids are UUIDv7, which sort by time. */
export function newestStoredId(items: TranscriptItem[]): string {
  return items.reduce((max, i) => (isStored(i) && i.key > max ? i.key : max), '')
}

/** Whether a stored message's text is the send's: the server trims it. */
function sameText(send: PendingSend, text: string | undefined): boolean {
  return send.text.trim() === (text ?? '').trim()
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
}

let sendSeq = 0

/** A fresh key for a send. */
export function newSendKey(): string {
  sendSeq += 1
  return `send-${sendSeq}`
}

/** Draws a send at the end of the transcript and marks the turn in flight. */
export function drawSend(s: TranscriptState, send: Pick<PendingSend, 'key' | 'text' | 'tags' | 'picks'>): TranscriptState {
  const item: TranscriptItem = {
    key: send.key,
    role: 'user',
    text: send.text,
    ...(send.tags.length ? { tags: send.tags } : {}),
    ...(send.picks?.length ? { picks: send.picks } : {}),
  }
  return { ...s, turnInFlight: true, items: [...s.items, item] }
}

/**
 * A user message the server announced as stored. One already shown changes
 * nothing (the server may announce it twice). Else it takes the place of the
 * send of `chat` it is, by id, or by text while the send has no id yet; that
 * send is settled and leaves the list. With no such send (another tab's
 * message) it goes at the end. Its turn is running.
 */
export function adoptUserMessage(
  s: TranscriptState,
  sends: PendingSend[],
  chat: string,
  m: AssistantMessage,
): { state: TranscriptState; sends: PendingSend[] } {
  if (s.items.some((i) => i.key === m.id)) return { state: s, sends }
  const mine = sends.filter((x) => x.chat === chat)
  const send = mine.find((x) => x.id === m.id) ?? mine.find((x) => x.id === undefined && sameText(x, m.content.text))
  const item = itemFromMessage(m)
  const drawn = send !== undefined && s.items.some((i) => i.key === send.key)
  const items = drawn ? s.items.map((i) => (i.key === send.key ? item : i)) : [...s.items, item]
  return { state: { ...s, items, turnInFlight: true }, sends: send ? sends.filter((x) => x !== send) : sends }
}

/**
 * A freshly loaded transcript with the sends it does not hold drawn at its
 * end, so the reply streams in below them. `held` names the sends whose stored
 * message the load holds or has passed: they are confirmed and can go. A
 * confirmed send is matched by its id: a load is the newest page by id, so one
 * with a later message was read after the send was stored, and the send is on
 * the page or above it (a long turn pushed it off). A send with no id yet may
 * be stored already: it is not drawn beside a message newer than itself with
 * its text, but stays in the list, since only its answer settles it.
 */
export function withUnconfirmed(loaded: TranscriptState, sends: PendingSend[]): { state: TranscriptState; held: string[] } {
  const ids = new Set(loaded.items.map((i) => i.key))
  const newest = newestStoredId(loaded.items)
  const taken = new Set(sends.map((x) => x.id))
  const held: string[] = []
  let state = loaded
  for (const send of sends) {
    if (send.id !== undefined) {
      if (ids.has(send.id) || send.id < newest) held.push(send.key)
      else state = drawSend(state, send)
      continue
    }
    const stored = loaded.items.find(
      (i) => i.role === 'user' && isStored(i) && i.key > send.after && !taken.has(i.key) && sameText(send, i.text),
    )
    if (stored) taken.add(stored.key)
    else state = drawSend(state, send)
  }
  return { state, held }
}

/** The keys of `chat`'s sends that have their answer. Read them before asking for a view: see `loadTranscript`. */
export function answeredSends(sends: PendingSend[], chat: string): string[] {
  return sends.filter((x) => x.chat === chat && x.id !== undefined).map((x) => x.key)
}

/**
 * `chat`'s transcript from a view just read, with the earlier messages `prev` holds of it and the
 * sends the view lacks, and the sends still to settle. `answered` names the sends that had their
 * answer before the view was asked for. They are settled whatever it holds: their messages were
 * stored by then, so one it lacks is above the page, or the chat was emptied since.
 */
export function loadTranscript(
  prev: TranscriptState | null,
  view: AssistantConversationView,
  sends: PendingSend[],
  chat: string,
  answered: string[],
): { state: TranscriptState; sends: PendingSend[] } {
  const page = transcriptFromView(view)
  const mine = sends.filter((x) => x.chat === chat && !answered.includes(x.key))
  // A kept message is older than the whole page, so the page alone settles what is held.
  const settled = new Set([...answered, ...withUnconfirmed(page, mine).held])
  return {
    state: withUnconfirmed(keepOlder(prev, page), mine).state,
    sends: sends.some((x) => settled.has(x.key)) ? sends.filter((x) => !settled.has(x.key)) : sends,
  }
}

/**
 * The send `key` came back stored as `messageId`. `s` is its chat's transcript, null when that is not
 * the one loaded. A transcript that already holds the message (it was read after the store) loses the
 * drawn copy, and the send is settled. One that shows neither (an older message with the same text was
 * taken for it) gets it drawn. Until its announcement or a load settles it, the send stays listed with
 * its id. Nothing changes when the announcement settled it first.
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
  const shown = s === null || s.items.some((i) => i.key === key)
  return { state: shown ? s : drawSend(s, send), sends: sends.map((x) => (x === send ? { ...x, id: messageId } : x)) }
}

/** The last user message with its tags, which Retry sends again; null when there is none. */
export function lastUserTurn(items: TranscriptItem[]): { text: string; tags: AssistantStoredTag[] } | null {
  for (let i = items.length - 1; i >= 0; i--) {
    if (items[i].role === 'user') return { text: items[i].text ?? '', tags: items[i].tags ?? [] }
  }
  return null
}
