import type { Landed, Notice, Patch, Session } from '@/api/loomTypes'
import { IDLE_ACTION, type ActionState } from './agentAction'
import { pushWaitsForTurn } from './agentPush'

/**
 * The rules of the Agents workspace's Land action. Pure and client-free (types only from `@/api/*`): the
 * hook that holds the per-agent state applies these.
 */

/** What a land came to: it landed, it had already landed, or it failed (the error is shown through `getLocalizedError`). */
export type LandOutcome =
  | { kind: 'landed' | 'already'; base: string; head: string; notices: Notice[] }
  | { kind: 'failed'; error: unknown }

/** LandState is one agent's land: whether a request is in flight, and how the last one ended (null: none yet). */
export type LandState = ActionState<LandOutcome>

/** NO_LAND is an agent that has not landed anything. */
export const NO_LAND: LandState = IDLE_ACTION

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

/**
 * landable: the branch has work to land. In the uncommitted view the files say nothing about it, so it is the commits
 * ahead of the base (`ahead`, null while loom can't tell, as when paused, which offers Land, disabled by `landBlock`); in
 * an older loom's diff against the base it is the files, as before.
 */
export function landable(patch: Patch, ahead: number | null): boolean {
  if (patch.against === 'head') return ahead === null || ahead > 0
  return (patch.files?.length ?? 0) > 0
}

/** Why a land can't start yet: the session is paused, or its turn is on. */
export type LandBlock = 'paused' | 'turn'

/**
 * landBlock: loom refuses a land of a paused session and of a busy one, so Land shows disabled with the reason. Paused
 * is the session's group or status; a turn is on by Push's gate (`pushWaitsForTurn`: working, or paused on a question).
 * Only what the page already holds is read; null when the page holds no session.
 */
export function landBlock(loom: Session | null): LandBlock | null {
  if (loom?.group === 'paused' || loom?.status === 'Paused') return 'paused'
  return pushWaitsForTurn(loom) ? 'turn' : null
}

/**
 * landWaitsFor is the uncommitted files a land waits for: loom refuses a land while the session's worktree has any, so
 * in the uncommitted view Land waits until the agent commits the files the tab lists. In an older loom's diff against
 * the base the files mix commits with the worktree, so it is 0 and loom's answer decides, as before.
 */
export function landWaitsFor(patch: Patch): number {
  return patch.against === 'head' ? (patch.files?.length ?? 0) : 0
}

/** landOffered: the Land button shows for a branch with work to land (`landable`), no close under way, and a user who manages the agent (role known). */
export function landOffered(facts: { landable: boolean; closing: boolean; canManage: boolean; roleKnown: boolean }): boolean {
  return facts.landable && !facts.closing && facts.canManage && facts.roleKnown
}
