// The messages this browser sent, per agent session. It lives outside React so that a send, its POST included,
// outlives the component that made it: a switch of item and back keeps the rows.
import { NO_SENDS, type SendsState } from './agentSends'

const states = new Map<string, SendsState>()
const listeners = new Map<string, Set<() => void>>()

/** The session's record; the same object until an update, as `useSyncExternalStore` needs of a snapshot. */
export function getSends(sessionKey: string): SendsState {
  return states.get(sessionKey) ?? NO_SENDS
}

/** Applies `fn` to the session's record; subscribers hear of it unless `fn` returns the record it was given. */
export function updateSends(sessionKey: string, fn: (s: SendsState) => SendsState): void {
  const held = getSends(sessionKey)
  const next = fn(held)
  if (next === held) return
  states.set(sessionKey, next)
  listeners.get(sessionKey)?.forEach((listener) => listener())
}

export function subscribeSends(sessionKey: string, listener: () => void): () => void {
  const set = listeners.get(sessionKey) ?? new Set<() => void>()
  set.add(listener)
  listeners.set(sessionKey, set)
  return () => {
    set.delete(listener)
  }
}
