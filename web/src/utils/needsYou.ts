import type { AgentSessionView, NeedsYouSession } from '@/api/agentSessions'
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
