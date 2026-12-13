import type { GraphNode } from './workItemGraph'

export interface CardMove {
  status: string
  category: string
  /** A done target while sub-items are unfinished. */
  blockedBySubItems: boolean
}

/**
 * The statuses a node can move to: its workflow transitions in order, without
 * its own status and without repeats. A status the list doesn't hold has an
 * empty category. Empty until the transitions load.
 */
export function cardMoves(
  node: Pick<GraphNode, 'status' | 'subItems'>,
  statuses: { name: string; category: string }[],
  transitions: Record<string, { to_status: string }[]> | undefined,
): CardMove[] {
  const unfinished = node.subItems !== null && node.subItems.total > node.subItems.completed
  const seen = new Set<string>()
  const moves: CardMove[] = []
  for (const t of transitions?.[node.status] ?? []) {
    if (t.to_status === node.status || seen.has(t.to_status)) continue
    seen.add(t.to_status)
    const category = statuses.find((s) => s.name === t.to_status)?.category ?? ''
    moves.push({ status: t.to_status, category, blockedBySubItems: category === 'done' && unfinished })
  }
  return moves
}

/** The one move to a done-category status, or null when there is none or more than one. */
export function markDoneMove(moves: CardMove[]): CardMove | null {
  const done = moves.filter((m) => m.category === 'done')
  return done.length === 1 ? done[0] : null
}

/** The start-blocked confirm applies: a blocked item entering in_progress from another category. */
export function moveNeedsStartConfirm(node: Pick<GraphNode, 'blocked' | 'category'>, to: CardMove): boolean {
  return node.blocked && to.category === 'in_progress' && node.category !== 'in_progress'
}

/** What the card's Assign to me offers: nothing, a one-click assign, or a take-over that asks first. */
export type AssignToMe = 'none' | 'assign' | 'takeOver'

/** The project roles the API accepts as an assignee (it refuses viewers, customers and non-members). */
const ASSIGNABLE_ROLES = new Set(['owner', 'admin', 'member'])

/**
 * What Assign to me offers on an item. `role` is the user's real project role from the members
 * list: undefined while it loads, and for a global admin who isn't a member, whom the API refuses
 * as an assignee.
 */
export function assignToMeAction(assigneeId: string | null, userId: string | undefined, role: string | undefined): AssignToMe {
  if (!userId || !role || !ASSIGNABLE_ROLES.has(role) || assigneeId === userId) return 'none'
  return assigneeId === null ? 'assign' : 'takeOver'
}
