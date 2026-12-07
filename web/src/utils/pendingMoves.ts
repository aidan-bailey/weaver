/**
 * A board's moves that are still waiting for the API, kept by item ID. A move
 * that starts agent sessions holds its response for a minute or more, so the
 * card sits in the column it was dropped on meanwhile. Client-free so Vitest
 * can import it.
 */

export interface PendingMove {
  /** The status the item was moved to. */
  to: string
  /** The API answered; the entry stays until the items show the item at `to`, so the card does not flicker back. */
  settled: boolean
}

export type PendingMoves = ReadonlyMap<string, PendingMove>

export const NO_PENDING_MOVES: PendingMoves = new Map()

interface MovedItem {
  id: string
  status: string
}

/** `moves` with `id` in flight towards `to`. */
export function startMove(moves: PendingMoves, id: string, to: string): PendingMoves {
  return new Map(moves).set(id, { to, settled: false })
}

/** `moves` with `id`'s response received; unchanged when `id` has no entry. */
export function settleMove(moves: PendingMoves, id: string): PendingMoves {
  const move = moves.get(id)
  if (!move || move.settled) return moves
  return new Map(moves).set(id, { ...move, settled: true })
}

/** `moves` without `id`; unchanged when `id` has no entry. */
export function dropMove(moves: PendingMoves, id: string): PendingMoves {
  if (!moves.has(id)) return moves
  const next = new Map(moves)
  next.delete(id)
  return next
}

/**
 * The status `item` is moving to, or undefined when it is not pending. A
 * settled move is over once the item shows the target status.
 */
export function pendingTarget(moves: PendingMoves, item: MovedItem): string | undefined {
  const move = moves.get(item.id)
  if (!move) return undefined
  if (move.settled && item.status === move.to) return undefined
  return move.to
}

/** The status to place `item` under: where it is moving to, else its own. */
export function statusWithPending(moves: PendingMoves, item: MovedItem): string {
  return pendingTarget(moves, item) ?? item.status
}

/**
 * `moves` without the settled entries whose item shows the target status or is
 * no longer in `items`; the same map when none is. An in-flight entry stays:
 * the status is stored before the actions run, so a refetch can show the
 * target while the response is still due.
 */
export function pruneSettledMoves(moves: PendingMoves, items: readonly MovedItem[]): PendingMoves {
  let next: Map<string, PendingMove> | null = null
  const statusOf = new Map(items.map((i) => [i.id, i.status]))
  for (const [id, move] of moves) {
    if (!move.settled) continue
    const status = statusOf.get(id)
    if (status === undefined || status === move.to) {
      next ??= new Map(moves)
      next.delete(id)
    }
  }
  return next ?? moves
}
