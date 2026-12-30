// The browser's record of the `next_step` messages it sent: one Claude reads mid-turn never becomes a turn, so
// once loom stops listing it only this record can draw it. A message of another mode joins it once `settle`
// (`agentSends.ts`) finds that loom's cut may have taken it from its turn. It is kept per agent session in the storage passed in.
// Spec: docs/superpowers/specs/2026-12-22-agent-chat-sends-stop-modes-design.md, "Where the browser's record lives".
import type { Turn } from '@/api/loomTypes'
import type { SendExtras } from './agentMessage'
import type { LocalSend, SendsState } from './agentSends'

export const STEERED_PREFIX = 'weaver_agent_steered:'
/** The most messages one session's record keeps, the newest. */
export const STEERED_MAX = 100
/** A session's record is dropped once its newest message is this old. */
export const STEERED_MAX_AGE_MS = 30 * 24 * 60 * 60 * 1000

/** Its `tags` and `files` are left out when it has none, as in a record made before messages had them. */
export interface SteeredMessage extends Partial<SendExtras> {
  id: string
  text: string
  /** Loom's `queued`, '' while the list has not shown the message. */
  queued: string
  /** The conversation it was sent in, '' before the browser knows it. */
  conversation: string
  /** Claude read it, mid-turn or in a turn loom cut: no turn will show it. */
  read: boolean
  /** When the browser first stored it, in ms. */
  savedAt: number
}

function isMessage(value: unknown): value is SteeredMessage {
  const m = value as Partial<SteeredMessage> | null
  return (
    typeof m?.id === 'string' &&
    typeof m.text === 'string' &&
    typeof m.queued === 'string' &&
    typeof m.conversation === 'string' &&
    typeof m.read === 'boolean' &&
    typeof m.savedAt === 'number' &&
    (m.tags === undefined || Array.isArray(m.tags)) &&
    (m.files === undefined || Array.isArray(m.files))
  )
}

function read(storage: Pick<Storage, 'getItem'>, key: string): SteeredMessage[] {
  try {
    const value: unknown = JSON.parse(storage.getItem(key) ?? '[]')
    return Array.isArray(value) ? value.filter(isMessage) : []
  } catch {
    return []
  }
}

export function loadSteered(storage: Pick<Storage, 'getItem'>, sessionKey: string): SteeredMessage[] {
  return read(storage, STEERED_PREFIX + sessionKey)
}

/** Every session's key, collected before any is removed: removing shifts the storage's indexes. */
function steeredKeys(storage: Pick<Storage, 'key' | 'length'>): string[] {
  const keys: string[] = []
  for (let i = 0; i < storage.length; i++) {
    const key = storage.key(i)
    if (key?.startsWith(STEERED_PREFIX)) keys.push(key)
  }
  return keys
}

/** Stores the session's record and drops the other sessions' old ones. Storage that throws is ignored. */
export function saveSteered(
  storage: Pick<Storage, 'setItem' | 'removeItem' | 'getItem' | 'key' | 'length'>,
  sessionKey: string,
  list: SteeredMessage[],
  now: number,
): void {
  const own = STEERED_PREFIX + sessionKey
  try {
    // Before the write, which a full storage may refuse.
    for (const key of steeredKeys(storage)) {
      const newest = Math.max(0, ...read(storage, key).map((m) => m.savedAt))
      if (key !== own && now - newest > STEERED_MAX_AGE_MS) storage.removeItem(key)
    }
    if (list.length === 0) storage.removeItem(own)
    else storage.setItem(own, JSON.stringify([...list].sort((a, b) => a.savedAt - b.savedAt).slice(-STEERED_MAX)))
  } catch {
    // Private mode or a full quota: the message is not followed, and one read mid-turn is drawn nowhere.
  }
}

export function clearSteered(storage: Pick<Storage, 'removeItem' | 'key' | 'length'>): void {
  try {
    for (const key of steeredKeys(storage)) storage.removeItem(key)
  } catch {
    // Signing out goes on.
  }
}

/** When the message was queued, in ms: loom's time, else the browser's when it stored it. */
function queuedAt(m: SteeredMessage): number {
  return m.queued === '' ? m.savedAt : Date.parse(m.queued)
}

/** The id of the last turn that began at or before `at`, null for none. */
function lastBegunBy(turns: Turn[], at: number): number | null {
  // Times are parsed: as strings, '10:00:00.5Z' sorts before '10:00:00Z'.
  let id: number | null = null
  for (const turn of turns) if (Date.parse(turn.at) <= at) id = turn.id
  return id
}

/**
 * The messages read mid-turn, by the id of the turn each is drawn after. A message queued before every loaded turn
 * is left out while earlier turns are not loaded: its turn is among them.
 */
export function steeredAfter(
  list: SteeredMessage[],
  turns: Turn[],
  conversation: string,
  earlier: number | null,
): Map<number, SteeredMessage[]> {
  const map = new Map<number, SteeredMessage[]>()
  const shown = list.filter((m) => m.read && m.conversation === conversation).sort((a, b) => queuedAt(a) - queuedAt(b))
  for (const message of shown) {
    const after = lastBegunBy(turns, queuedAt(message)) ?? (earlier === null ? turns[0]?.id : undefined)
    if (after === undefined) continue
    map.set(after, [...(map.get(after) ?? []), message])
  }
  return map
}

/**
 * The turn after which to say it was stopped: the last that began by `interruptedAt`. Null where that turn already
 * ends in loom's own note, so a stop never shows twice.
 */
export function stopAfter(interruptedAt: string | undefined, turns: Turn[]): number | null {
  if (interruptedAt === undefined) return null
  const id = lastBegunBy(turns, Date.parse(interruptedAt))
  const last = turns.find((turn) => turn.id === id)?.items?.at(-1)
  return last?.kind === 'note' && last.text === 'interrupted' ? null : id
}

/** The messages still waiting, as accepted sends, so that a reload keeps following them. */
export function pendingSends(list: SteeredMessage[]): LocalSend[] {
  return list
    .filter((m) => !m.read)
    .map((m) => ({
      key: m.id,
      id: m.id,
      text: m.text,
      tags: m.tags ?? [],
      files: m.files ?? [],
      mode: 'next_step',
      state: 'accepted',
      error: null,
      failure: null,
      knownIds: [],
      sinceTurn: -1,
      queued: m.queued,
      // A view of the session read before the message was stored may predate loom having it.
      acceptedAt: m.savedAt,
      leftAt: null,
      // For a message loom never listed, the time turns are matched by.
      sentAt: m.savedAt,
    }))
}

/** Adds the record's waiting messages to the sends that don't hold them. */
export function restoreSends(state: SendsState, list: SteeredMessage[]): SendsState {
  const held = new Set(state.sends.map((s) => s.id))
  const added = pendingSends(list).filter((send) => !held.has(send.id))
  return added.length === 0 ? state : { ...state, sends: [...state.sends, ...added] }
}

/** The record without the messages of `ids`; `list` itself when it holds none of them. */
export function forgetSteered(list: SteeredMessage[], ids: string[]): SteeredMessage[] {
  const next = list.filter((m) => !ids.includes(m.id))
  return next.length === list.length ? list : next
}

function recordOf(send: LocalSend, conversation: string, now: number): SteeredMessage {
  const message: SteeredMessage = { id: send.id, text: send.text, queued: send.queued, conversation, read: false, savedAt: now }
  if (send.tags.length > 0) message.tags = send.tags
  if (send.files.length > 0) message.files = send.files
  return message
}

/**
 * The record once the sends stand as `sends`: it holds each `next_step` message loom accepted, with loom's `queued`
 * once known, and none that loom lists as failed. It returns `list` itself when nothing changes.
 */
export function followSteered(list: SteeredMessage[], sends: LocalSend[], conversation: string, now: number): SteeredMessage[] {
  let next = list
  for (const send of sends) {
    if (send.mode !== 'next_step' || send.state !== 'accepted' || send.id === '') continue
    const held = next.find((m) => m.id === send.id)
    if (send.failure !== null) {
      if (held) next = next.filter((m) => m !== held)
    } else if (!held) {
      next = [...next, recordOf(send, conversation, now)]
    } else if (!held.read && send.queued !== '' && held.queued !== send.queued) {
      next = next.map((m) => (m === held ? { ...held, queued: send.queued } : m))
    }
  }
  return next
}

/**
 * The record once the POST of `send` is answered on a host with no transcript. Such a host ends the send at once, so
 * only the record can lead the chat to the message. An agent that is `Ready` takes a message as a turn at once; any
 * other may yet read it mid-turn, as one that has a permission dialog open does. `send` is undefined where it was
 * dropped while the POST was out. It returns `list` itself when nothing changes.
 */
export function recordAfterAnswer(
  list: SteeredMessage[],
  send: LocalSend | undefined,
  answer: { id: string; command: boolean },
  status: string,
  now: number,
): SteeredMessage[] {
  if (send === undefined || answer.command || status === 'Ready') return list
  return followSteered(list, [{ ...send, state: 'accepted', id: answer.id }], '', now)
}

/**
 * The record after `settle` took `before` to `after`: each message in `steered` is marked read, and every other one
 * that ended is gone. It returns `list` itself when nothing changes.
 */
export function settleSteered(
  list: SteeredMessage[],
  before: LocalSend[],
  after: LocalSend[],
  steered: LocalSend[],
  conversation: string,
  now: number,
): SteeredMessage[] {
  let next = list
  for (const send of before) {
    if (send.id === '' || after.some((s) => s.id === send.id)) continue
    const held = next.find((m) => m.id === send.id)
    if (steered.some((s) => s.id === send.id)) {
      const message = held ?? recordOf(send, '', now)
      // The conversation it was sent in, when the browser knew it: a /clear may have started another since.
      const marked = { ...message, conversation: message.conversation || conversation, read: true }
      next = held ? next.map((m) => (m === held ? marked : m)) : [...next, marked]
    } else if (held) {
      next = next.filter((m) => m !== held)
    }
  }
  return next
}
