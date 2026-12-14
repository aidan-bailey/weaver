import type { AgentSession } from '@/api/agentSessions'
import { shortBase } from '@/utils/agentChanges'

/**
 * The line that says where a session's work went: the pure rules behind AgentWhereabouts. Client-free (types only
 * from `@/api/*`). A live row shows only what a Land or Push through Weaver did; the base-branch text and the lost
 * text are for an ended row, since a live session's commits are still in its worktree. A merged branch (`merged_at`,
 * which merge tracking sets when the branch reached the default branch) is never lost: its commits went with the merge.
 */

export type WhereaboutsKey =
  | 'agent.where.onBase'
  | 'agent.where.landed'
  | 'agent.where.landedBehind'
  | 'agent.where.pushed'
  | 'agent.where.pushedThenEnded'
  | 'agent.where.pushedThenLive'
  | 'agent.where.pushedOn'
  | 'agent.where.lost'

/** One sentence of the line: its i18n key and params. */
export interface WhereaboutsPart {
  key: WhereaboutsKey
  params: Record<string, string | number>
}

/** whereaboutsParts is the line's sentences in order; [] when there is nothing to say. Heads are 7 characters. */
export function whereaboutsParts(
  s: Pick<AgentSession, 'ended_at' | 'head' | 'ahead' | 'landed' | 'pushed' | 'merged_at'>,
  formatDate: (iso: string) => string,
): WhereaboutsPart[] {
  const ended = s.ended_at != null
  const { ahead, landed, pushed } = s

  // Nothing can be lost at ahead 0, so the line says only that.
  if (ahead === 0) {
    if (landed) return [{ key: 'agent.where.landed', params: { base: landed.base, head: shortBase(landed.head) } }]
    return ended && s.head ? [{ key: 'agent.where.onBase', params: { head: shortBase(s.head) } }] : []
  }

  const parts: WhereaboutsPart[] = []
  if (landed) {
    const params = { base: landed.base, head: shortBase(landed.head) }
    parts.push(
      ahead != null && ahead > 0
        ? { key: 'agent.where.landedBehind', params: { ...params, count: ahead } }
        : { key: 'agent.where.landed', params },
    )
  }
  if (pushed) {
    if (pushed.head == null) {
      parts.push({ key: 'agent.where.pushedOn', params: { date: formatDate(pushed.at) } })
    } else {
      const head = shortBase(pushed.head)
      const key = pushed.head === s.head ? 'agent.where.pushed' : ended ? 'agent.where.pushedThenEnded' : 'agent.where.pushedThenLive'
      parts.push({ key, params: { head } })
    }
  }
  if (parts.length === 0 && ended && ahead != null && ahead > 0 && s.merged_at == null) {
    parts.push({ key: 'agent.where.lost', params: { count: ahead } })
  }
  return parts
}
