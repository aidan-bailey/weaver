import type {
  AssistantConversationView,
  AssistantEvent,
  AssistantInvokedSkill,
  AssistantMessage,
  AssistantRunRef,
  AssistantStoredPick,
  AssistantStoredTag,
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
}

export interface TranscriptState {
  items: TranscriptItem[]
  partial: string
  turnInFlight: boolean
  lastSeq: number
  /** tool_started summaries by tool_use_id, until tool_finished. */
  toolSummaries?: Record<string, string>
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
      return { ...base, text: c.text ?? '' }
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
    toolSummaries: {},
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

/**
 * A reloaded newest page with the earlier messages `prev` had loaded put back before it, so a reload
 * (the dock switching back to the assistant, a dropped stream) keeps what the user scrolled up to read.
 * Only when the page starts on a message `prev` holds after earlier ones, so nothing is missing in
 * between; otherwise (a new chat, more new messages than a page) the page as it is. Like
 * `prependOlder`, a kept approval is never answerable.
 */
export function keepOlder(prev: TranscriptState | null, fresh: TranscriptState): TranscriptState {
  const first = fresh.items[0]
  const at = prev && first ? prev.items.findIndex((i) => i.key === first.key) : -1
  if (!prev || at <= 0) return fresh
  const older = prev.items.slice(0, at).map((i) => (i.role === 'approval' ? { ...i, pending: false } : i))
  return { ...fresh, items: [...older, ...fresh.items], olderCursor: prev.olderCursor }
}

/** Applies one streamed event; events at or before lastSeq are ignored. */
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
      next.items = [...s.items, { key, role: 'assistant', text: e.text ?? '' }]
      break
    case 'tool_started':
      if (e.tool_use_id) next.toolSummaries = { ...s.toolSummaries, [e.tool_use_id]: e.summary ?? '' }
      break
    case 'tool_finished': {
      const summaries = { ...s.toolSummaries }
      const summary = e.tool_use_id ? summaries[e.tool_use_id] : undefined
      if (e.tool_use_id) delete summaries[e.tool_use_id]
      next.toolSummaries = summaries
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
    case 'process_exited':
      next.turnInFlight = false
      next.partial = ''
      next.items = s.items.map((i) => (i.role === 'approval' && i.pending ? { ...i, pending: false } : i))
      break
  }
  return next
}

/**
 * A message this browser sent that no loaded transcript holds yet. The server
 * stores a message only after its turn starts, and a reload replaces the whole
 * transcript, so the sends live apart from it and are drawn back into each load.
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
 * A freshly loaded transcript with the sends it does not hold drawn at its
 * end, so the reply streams in below them. `held` names the sends whose stored
 * message the load holds or has passed: they are confirmed and can go. A send
 * is matched by its stored id alone, never by its text, so one with no id yet
 * is always drawn. Stored ids are UUIDv7, which sort by time, and a load is the
 * newest page by id: a load with a later message was read after the send was
 * stored, so the send is on the page or above it (a long turn pushed it off).
 */
export function withUnconfirmed(loaded: TranscriptState, sends: PendingSend[]): { state: TranscriptState; held: string[] } {
  const ids = new Set(loaded.items.map((i) => i.key))
  const newest = loaded.items.reduce((max, i) => (i.key > max ? i.key : max), '')
  const held: string[] = []
  let state = loaded
  for (const send of sends) {
    if (send.id !== undefined && (ids.has(send.id) || send.id < newest)) held.push(send.key)
    else state = drawSend(state, send)
  }
  return { state, held }
}

/**
 * The send `key` came back stored as `messageId`, but a load that read after
 * the store already holds that message: the transcript without the drawn copy,
 * or null when the transcript does not hold it.
 */
export function takeHeldSend(s: TranscriptState, key: string, messageId: string): TranscriptState | null {
  if (!s.items.some((i) => i.key === messageId)) return null
  return { ...s, items: s.items.filter((i) => i.key !== key) }
}

/**
 * A turn of `chat` ended: its confirmed sends' Send calls returned, so their
 * messages are stored, and a later load holds them or has passed them. They
 * can go. The list comes back as it was when there is nothing to drop.
 */
export function dropConfirmed(sends: PendingSend[], chat: string): PendingSend[] {
  const done = (s: PendingSend) => s.chat === chat && s.id !== undefined
  return sends.some(done) ? sends.filter((s) => !done(s)) : sends
}

/** The last user message with its tags, which Retry sends again; null when there is none. */
export function lastUserTurn(items: TranscriptItem[]): { text: string; tags: AssistantStoredTag[] } | null {
  for (let i = items.length - 1; i >= 0; i--) {
    if (items[i].role === 'user') return { text: items[i].text ?? '', tags: items[i].tags ?? [] }
  }
  return null
}
