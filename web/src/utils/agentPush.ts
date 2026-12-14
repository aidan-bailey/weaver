import type { Notice, Session } from '@/api/loomTypes'
import { IDLE_ACTION, type ActionState } from './agentAction'

/**
 * The rules of the Agents workspace's Push action. Pure and client-free (types only from `@/api/*`): the hook
 * that holds the per-agent state applies these.
 */

/** What a push came to: it was pushed (loom's notices say what it did), or it failed (the error is shown through `getLocalizedError`). */
export type PushOutcome = { kind: 'pushed'; notices: Notice[] } | { kind: 'failed'; error: unknown }

/** PushState is one agent's push: whether a request is in flight, and how the last one ended (null: none yet). */
export type PushState = ActionState<PushOutcome>

/** NO_PUSH is an agent that has not pushed anything. */
export const NO_PUSH: PushState = IDLE_ACTION

/**
 * pushOutcome reads loom's answer: pushed, with its notices (none sent reads as an empty list). An answer that is
 * not an object (a 200 loom should never send) is a failure, not a throw.
 */
export function pushOutcome(answer: unknown): PushOutcome {
  if (typeof answer !== 'object' || answer === null || Array.isArray(answer)) {
    return { kind: 'failed', error: new Error('loom sent an unreadable push answer') }
  }
  const { notices } = answer as { notices?: unknown }
  return { kind: 'pushed', notices: Array.isArray(notices) ? (notices as Notice[]) : [] }
}

/**
 * pushWaitsForTurn: loom accepts a push mid-turn and would commit the work in progress, so Weaver offers Push only
 * between turns. A turn is still on while the agent works (group `working`) and while a question or permission dialog
 * is open (status `Prompting`, group `needs_you`): that turn is paused on the owner, not ended. The wait is this UI
 * gate alone; the API relays a push whenever it is asked.
 */
export function pushWaitsForTurn(loom: Session | null): boolean {
  return loom?.group === 'working' || loom?.status === 'Prompting'
}

/** pushedText is the i18n key and params of the line that confirms a push; a session without a branch name gets the form that names none. */
export function pushedText(branch: string): { key: 'agentPush.pushed' | 'agentPush.pushedNoBranch'; params: { branch?: string } } {
  return !branch ? { key: 'agentPush.pushedNoBranch', params: {} } : { key: 'agentPush.pushed', params: { branch } }
}
