import type { AgentSessionView, NeedsYouSession } from '@/api/agentSessions'
import type { AssistantTab } from '@/api/assistantTypes'
import type { Session } from '@/api/loomTypes'
import { closeWaitsOnYou, type CloseWaitFacts } from '@/utils/agentSession'
import { formatDuration } from '@/utils/duration'
import { toUrlSegment } from '@/utils/namespaceUrl'

/** The text the Feed's Approve button sends as a reply. */
export const APPROVE_TEXT = 'Approve'

/** Why a session waits on the user: it needs an answer, or it finished and awaits review. */
export type WaitKind = 'answer' | 'review'

/** What every list needs of a session row to group it; the close columns are what tell a close that waits on a question. */
export interface WaitingSession extends CloseWaitFacts {
  session_group: string | null
  verdict: string | null
}

/**
 * waitKind is how the session waits on the user: 'answer' when it needs you, 'review' when it finished
 * (`done`); null when it does not wait, once it ended, and while it is closing, but for the close that
 * waits on a question (closeWaitsOnYou), which is 'answer'.
 */
export function waitKind(s: WaitingSession): WaitKind | null {
  if (s.ended_at) return null
  if (s.close_requested_at) return closeWaitsOnYou(s) ? 'answer' : null
  if (s.session_group === 'needs_you') return 'answer'
  if (s.session_group === 'your_turn' && s.verdict === 'done') return 'review'
  return null
}

/** isWaitingOnUser: the session needs the user, or finished (`done`) and awaits review; never once it ended, and while it closes only for the close that waits on a question. */
export function isWaitingOnUser(s: WaitingSession): boolean {
  return waitKind(s) !== null
}

/** chatWaitKind is how an item chat waits on the user: a pending approval or a `needs_you` verdict asks for an answer, an idle chat judged `done` for review. */
export function chatWaitKind(tab: AssistantTab): WaitKind | null {
  if (tab.kind !== 'item') return null
  if (tab.awaiting_approval) return 'answer'
  if (tab.turn_in_flight) return null
  if (tab.attention?.verdict === 'needs_you') return 'answer'
  if (tab.attention?.verdict === 'done') return 'review'
  return null
}

/** One waiting row as a list shows it: `since` is when it began to wait (UTC), null when unknown. */
export interface Wait {
  kind: WaitKind
  reason: string
  approval: boolean
  since: string | null
}

/** sessionWait is the wait of an agent session row, null when it does not wait on the user. */
export function sessionWait(row: WaitingSession & { wait_reason: string | null; status_since?: string | null }): Wait | null {
  const kind = waitKind(row)
  if (!kind) return null
  return { kind, reason: row.wait_reason ?? '', approval: false, since: row.status_since ?? null }
}

/** chatWait is the wait of an item chat, null when it does not wait on the user. */
export function chatWait(tab: AssistantTab): Wait | null {
  const kind = chatWaitKind(tab)
  if (!kind) return null
  if (tab.awaiting_approval) return { kind, reason: '', approval: true, since: null }
  return { kind, reason: tab.attention?.gist ?? '', approval: false, since: tab.attention?.at ?? null }
}

/** waitedFor: a bare duration ("5m", "1h 30m"), "< 1m" under a minute or for a time in the future; null when `since` is null or not a date. */
export function waitedFor(since: string | null | undefined, now: number): string | null {
  if (!since) return null
  const at = Date.parse(since)
  if (Number.isNaN(at)) return null
  const seconds = Math.floor((now - at) / 1000)
  return seconds < 60 ? '< 1m' : formatDuration(seconds)
}

/**
 * stillWaiting: whether a Feed entry should stay listed given the live session view. Only a view that
 * shows the session ended, or loom saying it no longer waits, drops it; no view, an unreachable loom
 * and a missing loom session keep it. A view with no session (only a pending start) has nothing waiting.
 * A closing session stays only while its close waits on a question (closeWaitsOnYou) and, with loom
 * read, loom still says Prompting; every other closing session leaves.
 */
export function stillWaiting(view: AgentSessionView | null | undefined): boolean {
  if (!view) return true
  if (!view.session || view.session.ended_at) return false
  if (view.session.close_requested_at) {
    return closeWaitsOnYou(view.session) && (!view.loom || view.loom.status === 'Prompting')
  }
  if (view.loom) {
    return isWaitingOnUser({ session_group: view.loom.group, verdict: view.loom.verdict ?? null })
  }
  return true
}

/** What an expanded Feed entry shows below its header. */
export type EntryBody = 'loading' | 'unreachable' | 'closing' | 'readOnly' | 'asks' | 'reply'

/**
 * entryBody picks what an entry shows: with no view yet, 'loading', or 'unreachable' once the read `failed`.
 * A close that waits on a question is 'closing' whatever loom asks, since a closing session takes no reply
 * or answer: the entry shows the step's text and Skip wrap-up.
 */
export function entryBody(view: AgentSessionView | null | undefined, canAnswer: boolean, failed = false): EntryBody {
  if (!view) return failed ? 'unreachable' : 'loading'
  if (view.session && closeWaitsOnYou(view.session)) return 'closing'
  if (!view.loom) return 'unreachable'
  if (!canAnswer) return 'readOnly'
  if ((view.loom.asks ?? []).length > 0) return 'asks'
  return 'reply'
}

/** entryReason is why the session waits: the first non-empty of loom's reason, gist, last message and the stored reason. */
export function entryReason(row: Pick<NeedsYouSession, 'wait_reason'>, loom: Session | null): string {
  return loom?.wait?.reason || loom?.gist || loom?.last_message || row.wait_reason || ''
}

/** itemAgentTabPath is the work item page with `?tab=agent`, which opens the Agents dock on it. */
export function itemAgentTabPath(namespaceSlug: string, projectKey: string, itemNumber: number): string {
  return `/${toUrlSegment(namespaceSlug)}/projects/${projectKey}/items/${itemNumber}?tab=agent`
}

/** needsYouBadge is the count of agents that need an answer (not the finished ones, nor a closing one); undefined when there are none. */
export function needsYouBadge(rows: WaitingSession[] | undefined): number | undefined {
  const n = (rows ?? []).filter((r) => waitKind(r) === 'answer').length
  return n > 0 ? n : undefined
}

/** chatVerdictWaits: an item chat's last turn ended and its judge said `needs_you`; never while a turn runs. */
export function chatVerdictWaits(tab: AssistantTab): boolean {
  return !tab.turn_in_flight && tab.attention?.verdict === 'needs_you'
}

/** chatWaitsOnYou: an item chat's approval is pending, or its last turn asked something of the user. */
export function chatWaitsOnYou(tab: AssistantTab): boolean {
  return tab.kind === 'item' && (tab.awaiting_approval || chatVerdictWaits(tab))
}

/**
 * waitingChats keeps the item chats that wait on the user: those with a verdict first, the longest
 * waiting (oldest `attention.at`) first, then those that only await an approval, in list order.
 */
export function waitingChats(tabs: AssistantTab[] | undefined): AssistantTab[] {
  const waiting = (tabs ?? []).filter(chatWaitsOnYou)
  const byVerdict = waiting
    .filter((t) => t.kind === 'item' && chatVerdictWaits(t))
    .sort((a, b) => Date.parse(a.attention!.at) - Date.parse(b.attention!.at))
  const approvalOnly = waiting.filter((t) => !chatVerdictWaits(t))
  return [...byVerdict, ...approvalOnly]
}

/** finishedChats keeps the idle item chats judged `done` (awaiting review), the newest `attention.at` first; a time missing or unreadable sorts last, in list order. */
export function finishedChats(tabs: AssistantTab[] | undefined): AssistantTab[] {
  const at = (t: AssistantTab): number => {
    const ms = Date.parse(t.attention?.at ?? '')
    return Number.isNaN(ms) ? -Infinity : ms
  }
  return (tabs ?? [])
    .filter((t) => chatWaitKind(t) === 'review')
    .sort((a, b) => {
      const x = at(a)
      const y = at(b)
      return x === y ? 0 : y > x ? 1 : -1
    })
}

/** sumBadge adds badge counts: undefined when none of them is above zero. */
export function sumBadge(...counts: (number | undefined)[]): number | undefined {
  const sum = counts.reduce<number>((n, c) => n + (c ?? 0), 0)
  return sum > 0 ? sum : undefined
}

/**
 * itemChatPath is the work item page with `?tab=assistant`, which opens the dock on the item's chat;
 * with `agentKey`, on that agent's chat.
 */
export function itemChatPath(namespaceSlug: string, projectKey: string, itemNumber: number, agentKey?: string): string {
  const path = `/${toUrlSegment(namespaceSlug)}/projects/${projectKey}/items/${itemNumber}?tab=assistant`
  return agentKey === undefined ? path : `${path}&agent=${encodeURIComponent(agentKey)}`
}

/**
 * feedErrors lists the load errors the Feed shows, the sessions' first, then the chats': each one that failed,
 * so one list's failure never hides the other's. The same error reported twice shows once.
 */
export function feedErrors(sessionsError: unknown, chatsError: unknown): unknown[] {
  const failed = [sessionsError, chatsError].filter((e) => e !== null && e !== undefined)
  return failed.filter((e, i) => failed.indexOf(e) === i)
}
