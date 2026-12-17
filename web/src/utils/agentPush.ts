import type { Notice, Session, SessionPush } from '@/api/loomTypes'
import { IDLE_ACTION, type ActionState } from './agentAction'
import { shortBase } from './agentChanges'
import { relativeTime } from './relativeTime'

/**
 * The rules of the Agents workspace's Push action. Pure and client-free (types only from `@/api/*`): the hook
 * that holds the per-agent state applies these.
 */

/**
 * What loom's push state said when a push failed: its last push's time, its latest failure's time and the status
 * kind. The failure's alert is judged against it, so loom's times are compared only with loom's own.
 */
export interface PushSeen {
  at: string
  error_at: string
  kind: PushStatus['kind']
}

/**
 * What a push came to: it was pushed (loom's notices say what it did), or it failed (the error is shown through
 * `getLocalizedError`; `seen` is loom's push state when the failure came back, null when none was known).
 */
export type PushOutcome = { kind: 'pushed'; notices: Notice[] } | { kind: 'failed'; error: unknown; seen: PushSeen | null }

/** PushState is one agent's push: whether a request is in flight, and how the last one ended (null: none yet). */
export type PushState = ActionState<PushOutcome>

/** NO_PUSH is an agent that has not pushed anything. */
export const NO_PUSH: PushState = IDLE_ACTION

/**
 * pushOutcome reads loom's answer: pushed, with its notices (none sent reads as an empty list). An answer that is
 * not an object (a 200 loom should never send) is a failure, not a throw, recorded with `seen`.
 */
export function pushOutcome(answer: unknown, seen: PushSeen | null): PushOutcome {
  if (typeof answer !== 'object' || answer === null || Array.isArray(answer)) {
    return { kind: 'failed', error: new Error('loom sent an unreadable push answer'), seen }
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

/** BranchFacts is what the Changes tab reads of the session's branch: its head ('' while unknown), the commits ahead of its base (null while loom can't tell), and loom's push state (null from a loom without push-on-commit). */
export interface BranchFacts {
  head: string
  ahead: number | null
  push: SessionPush | null
}

/** branchFacts reads a loom session's branch facts; `ahead` counts only when loom knows the parity. */
export function branchFacts(loom: Session): BranchFacts {
  return {
    head: loom.head ?? '',
    ahead: loom.parity_known === true && typeof loom.ahead === 'number' ? loom.ahead : null,
    push: typeof loom.push === 'object' && loom.push !== null ? loom.push : null,
  }
}

/** PushStatus is what the push status line says, from loom's push state and the branch. */
export type PushStatus =
  | { kind: 'failed'; error: string }
  | { kind: 'pushed'; head: string; at: string }
  | { kind: 'off' | 'behind'; last: { head: string; at: string } | null }
  | { kind: 'none' }

/**
 * pushStatus reads the status, first match wins: loom's latest push failed; the branch's head is what was pushed; the
 * branch has nothing ahead of its base (nothing to push); the workspace doesn't push on commit; the head is unknown;
 * else commits are not pushed yet. `last` is the last push, when loom has pushed since its daemon started.
 */
export function pushStatus(push: SessionPush, head: string, ahead: number | null): PushStatus {
  if (push.error !== '') return { kind: 'failed', error: push.error }
  if (head !== '' && push.head === head) return { kind: 'pushed', head, at: push.at }
  if (ahead === 0) return { kind: 'none' }
  const last = push.head !== '' ? { head: push.head, at: push.at } : null
  if (!push.auto) return { kind: 'off', last }
  if (head === '') return { kind: 'none' }
  return { kind: 'behind', last }
}

/** pushSeen is what a failure records of loom's push state (`facts.push`); null without it. */
export function pushSeen(facts: BranchFacts | null): PushSeen | null {
  if (!facts?.push) return null
  return { at: facts.push.at, error_at: facts.push.error_at, kind: pushStatus(facts.push, facts.head, facts.ahead).kind }
}

/**
 * pushFailureShown: whether a failed push's own alert still shows. A loom with push state (`facts.push`) reports the
 * branch itself, in a status line, so the alert goes once loom has pushed or failed since the failure was recorded
 * (its `at` or `error_at` differs from the snapshot), or once the status reads pushed where it did not then. Only
 * loom's values are compared, never the browser's clock. Any other change of status (a new commit turning pushed
 * into behind) leaves it: loom has not reported this failure. A failure recorded with no push state held has a
 * snapshot of none, so any push state loom reports differs from it. Without push state the alert is the only report.
 */
export function pushFailureShown(outcome: { seen: PushSeen | null }, facts: BranchFacts): boolean {
  const now = pushSeen(facts)
  if (now === null) return true
  const { seen } = outcome
  if (now.at !== seen?.at || now.error_at !== seen?.error_at) return false
  return now.kind !== 'pushed' || seen?.kind === 'pushed'
}

/** pushNowOffered: "Push now" shows after a failure, with push on commit off, and while commits wait; never once pushed or with nothing to push. */
export function pushNowOffered(status: PushStatus): boolean {
  return status.kind === 'failed' || status.kind === 'off' || status.kind === 'behind'
}

export type PushStatusKey =
  | 'agentPush.status.failed'
  | 'agentPush.status.pushed'
  | 'agentPush.status.pushedUndated'
  | 'agentPush.status.off'
  | 'agentPush.status.behind'
  | 'agentPush.status.last'
  | 'agentPush.status.lastUndated'

/** One part of the push status line: an i18n key and its params. */
export interface PushStatusPart {
  key: PushStatusKey
  params: Record<string, string>
}

/**
 * A push's time worded against `now` (epoch ms) in `language`, such as "2 minutes ago"; '' when `iso` doesn't parse.
 * Loom's clock can run ahead of the browser's, and a push is never in the future, so a later time reads as now.
 */
export function pushedWhen(iso: string, now: number, language: string): string {
  return relativeTime(Date.parse(iso) > now ? new Date(now).toISOString() : iso, now, language)
}

/**
 * pushStatusParts is the status line as i18n keys and params, in order: the status, then the last push for off and
 * behind. `when` words a time ('' when it can't, which drops the time from the line). Heads are short.
 */
export function pushStatusParts(status: PushStatus, when: (iso: string) => string): PushStatusPart[] {
  const dated = (head: string, at: string, key: 'agentPush.status.pushed' | 'agentPush.status.last', undated: 'agentPush.status.pushedUndated' | 'agentPush.status.lastUndated'): PushStatusPart => {
    const w = when(at)
    return w ? { key, params: { head: shortBase(head), when: w } } : { key: undated, params: { head: shortBase(head) } }
  }
  switch (status.kind) {
    case 'failed':
      return [{ key: 'agentPush.status.failed', params: { error: status.error } }]
    case 'pushed':
      return [dated(status.head, status.at, 'agentPush.status.pushed', 'agentPush.status.pushedUndated')]
    case 'off':
    case 'behind': {
      const first: PushStatusPart = { key: status.kind === 'off' ? 'agentPush.status.off' : 'agentPush.status.behind', params: {} }
      return status.last ? [first, dated(status.last.head, status.last.at, 'agentPush.status.last', 'agentPush.status.lastUndated')] : [first]
    }
    case 'none':
      return []
  }
}
