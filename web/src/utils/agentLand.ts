import type { Landed, Notice, Patch } from '@/api/loomTypes'

/**
 * The rules of the Agents workspace's Land action. Pure and client-free (types only from `@/api/*`): the
 * hook that holds the per-agent state applies these.
 */

/** What a land came to: it landed, it had already landed, or it failed (the error is shown through `getLocalizedError`). */
export type LandOutcome =
  | { kind: 'landed' | 'already'; base: string; head: string; notices: Notice[] }
  | { kind: 'failed'; error: unknown }

/** LandState is one agent's land: whether a request is in flight, and how the last one ended (null: none yet). */
export interface LandState {
  running: boolean
  outcome: LandOutcome | null
}

/** NO_LAND is an agent that has not landed anything. */
export const NO_LAND: LandState = Object.freeze({ running: false, outcome: null })

const HEAD = /^([0-9a-f]{40}|[0-9a-f]{64})$/

/**
 * reviewedHead is the commit the diff on screen was read at: the patch's `head` when it is 40 or 64 lowercase
 * hex characters, else null (no patch, a loom older than the guard, or a malformed value). Only a valid one
 * is sent with the land, since loom's decoder rejects what it does not know.
 */
export function reviewedHead(patch: Patch | null | undefined): string | null {
  const head = patch?.head
  return head !== undefined && HEAD.test(head) ? head : null
}

/**
 * landOutcome reads loom's answer: `already` when the change had landed before, else `landed`. An answer that is
 * not an object with a string `base` and `head` (a 200 loom should never send) is a failure, not a throw: the
 * outcome line draws `base` and `head`, so a malformed one must never reach it.
 */
export function landOutcome(landed: unknown): LandOutcome {
  if (typeof landed !== 'object' || landed === null) return { kind: 'failed', error: new Error('loom sent an unreadable land answer') }
  const { base, head, already, notices } = landed as Partial<Landed>
  if (typeof base !== 'string' || typeof head !== 'string') return { kind: 'failed', error: new Error('loom sent an unreadable land answer') }
  return { kind: already ? 'already' : 'landed', base, head, notices: Array.isArray(notices) ? notices : [] }
}

/** landStarted marks an agent's land as running and clears its last outcome; an agent already running returns `states` itself. */
export function landStarted(states: Record<string, LandState>, itemKey: string): Record<string, LandState> {
  if (states[itemKey]?.running) return states
  return { ...states, [itemKey]: { running: true, outcome: null } }
}

/** landSettled ends an agent's land with its outcome and leaves every other agent's state as it was. */
export function landSettled(states: Record<string, LandState>, itemKey: string, outcome: LandOutcome): Record<string, LandState> {
  return { ...states, [itemKey]: { running: false, outcome } }
}

/** landOffered: the Land button shows for a change with files, no close under way, and a user who manages the agent (role known). */
export function landOffered(facts: { files: number; closing: boolean; canManage: boolean; roleKnown: boolean }): boolean {
  return facts.files > 0 && !facts.closing && facts.canManage && facts.roleKnown
}
