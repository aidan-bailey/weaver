import type { AgentSessionView, NeedsYouSession } from '@/api/agentSessions'
import type { AssistantTab } from '@/api/assistantTypes'
import type { Session } from '@/api/loomTypes'
import { toUrlSegment } from '@/utils/namespaceUrl'

/** The text the Feed's Approve button sends as a reply. */
export const APPROVE_TEXT = 'Approve'

/** isWaitingOnUser: the session needs the user, or finished (`done`) and awaits review; never once it ended. */
export function isWaitingOnUser(s: {
  session_group: string | null
  verdict: string | null
  ended_at?: string | null
}): boolean {
  if (s.ended_at) return false
  return s.session_group === 'needs_you' || (s.session_group === 'your_turn' && s.verdict === 'done')
}

/**
 * stillWaiting: whether a Feed entry should stay listed given the live session view. Only a view that
 * shows the session ended, or loom saying it no longer waits, drops it; no view, an unreachable loom
 * and a missing loom session keep it. A view with no session (only a pending start) has nothing waiting.
 */
export function stillWaiting(view: AgentSessionView | null | undefined): boolean {
  if (!view) return true
  if (!view.session || view.session.ended_at) return false
  if (view.loom) {
    return isWaitingOnUser({ session_group: view.loom.group, verdict: view.loom.verdict ?? null })
  }
  return true
}

/** What an expanded Feed entry shows below its header. */
export type EntryBody = 'loading' | 'unreachable' | 'readOnly' | 'asks' | 'reply'

/** entryBody picks what an entry shows: with no view yet, 'loading', or 'unreachable' once the read `failed`. */
export function entryBody(view: AgentSessionView | null | undefined, canAnswer: boolean, failed = false): EntryBody {
  if (!view) return failed ? 'unreachable' : 'loading'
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

/** needsYouBadge is the sidebar count: the number of rows, undefined when there are none. */
export function needsYouBadge(rows: unknown[] | undefined): number | undefined {
  return rows && rows.length > 0 ? rows.length : undefined
}

/** chatWaitsOnYou: an item chat's approval is pending, or its last turn asked something of the user. */
export function chatWaitsOnYou(tab: AssistantTab): boolean {
  return tab.kind === 'item' && (tab.awaiting_approval || (!tab.turn_in_flight && tab.attention?.verdict === 'needs_you'))
}

/** A waiting chat whose judge said `needs_you`; its time orders the Feed. */
function verdictWait(tab: AssistantTab): boolean {
  return !tab.turn_in_flight && tab.attention?.verdict === 'needs_you'
}

/**
 * waitingChats keeps the item chats that wait on the user: those with a verdict first, the longest
 * waiting (oldest `attention.at`) first, then those that only await an approval, in list order.
 */
export function waitingChats(tabs: AssistantTab[] | undefined): AssistantTab[] {
  const waiting = (tabs ?? []).filter(chatWaitsOnYou)
  const byVerdict = waiting
    .filter((t) => t.kind === 'item' && verdictWait(t))
    .sort((a, b) => Date.parse(a.attention!.at) - Date.parse(b.attention!.at))
  const approvalOnly = waiting.filter((t) => !verdictWait(t))
  return [...byVerdict, ...approvalOnly]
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
