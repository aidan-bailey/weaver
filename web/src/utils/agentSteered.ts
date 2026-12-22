// The browser's record of the `next_step` messages it sent: one Claude reads mid-turn never becomes a turn, so
// once loom stops listing it only this record can draw it. It is kept per agent session in the storage passed in.
// Spec: docs/superpowers/specs/2026-12-22-agent-chat-sends-stop-modes-design.md, "Where the browser's record lives".
import type { Turn } from '@/api/loomTypes'
import type { LocalSend, SendsState } from './agentSends'

export const STEERED_PREFIX = 'weaver_agent_steered:'
/** The most messages one session's record keeps, the newest. */
export const STEERED_MAX = 100
/** A session's record is dropped once its newest message is this old. */
export const STEERED_MAX_AGE_MS = 30 * 24 * 60 * 60 * 1000

/**
 * How far the browser's clock may run ahead of loom's, and the send's answer lag the message being queued, when a
 * message loom never listed is matched to turns by when it was saved.
 */
const UNLISTED_MARGIN_MS = 60_000

export interface SteeredMessage {
  id: string
  text: string
  /** Loom's `queued`, '' while the list has not shown the message. */
  queued: string
  /** The conversation it was sent in, '' before the browser knows it. */
  conversation: string
  /** Claude read it mid-turn: no turn will show it. */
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
    typeof m.savedAt === 'number'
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
    // Private mode or a full quota: the message is then followed only while the page stays.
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
      mode: 'next_step',
      state: 'accepted',
      error: null,
      failure: null,
      knownIds: [],
      sinceTurn: -1,
      queued: m.queued,
      // Any view of the session may show that it has left loom's list.
      acceptedAt: 0,
      leftAt: null,
    }))
}

/**
 * Adds the record's waiting messages to the sends that don't hold them. One loom never listed has no time of loom's
 * to match turns by, so it takes a `sinceTurn` from the loaded turns older than it.
 */
export function restoreSends(state: SendsState, list: SteeredMessage[], turns: Turn[]): SendsState {
  const held = new Set(state.sends.map((s) => s.id))
  const added = pendingSends(list)
    .filter((send) => !held.has(send.id))
    .map((send) => {
      if (send.queued !== '') return send
      const savedAt = list.find((m) => m.id === send.id)?.savedAt ?? 0
      return { ...send, sinceTurn: lastBegunBy(turns, savedAt - UNLISTED_MARGIN_MS) ?? -1 }
    })
  return added.length === 0 ? state : { ...state, sends: [...state.sends, ...added] }
}

/** The record without the messages of `ids`; `list` itself when it holds none of them. */
export function forgetSteered(list: SteeredMessage[], ids: string[]): SteeredMessage[] {
  const next = list.filter((m) => !ids.includes(m.id))
  return next.length === list.length ? list : next
}

function recordOf(send: LocalSend, conversation: string, now: number): SteeredMessage {
  return { id: send.id, text: send.text, queued: send.queued, conversation, read: false, savedAt: now }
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
