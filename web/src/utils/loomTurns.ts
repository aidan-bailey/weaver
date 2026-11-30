// Turn paging and labels, ported from loom internal/web/ui/src/api/reads.ts (mergeTurns,
// fetchTurns' query) and conversation/TurnList.tsx (turnLabel, clock) @ e68262ec.
import type { Turn, Turns, TurnsParams } from '@/api/loomTypes'

export type TurnsLoad = 'newest' | 'refresh' | 'earlier'

/** The turns held for a conversation, oldest first. */
export interface HeldTurns {
  conversation: string
  turns: Turn[]
  /** The `before` of the page ahead of the first held turn; null when there is none. */
  earlier: number | null
  /** The most records any page reported unreadable: once set it stays set. */
  skipped: number
}

/** mergeTurns folds a page into what is held, by the kind of load that read it. */
export function mergeTurns(held: HeldTurns | undefined, page: Turns, load: TurnsLoad): HeldTurns {
  const skipped = Math.max(held?.skipped ?? 0, page.skipped)
  const turns = page.turns ?? []
  if (held === undefined || page.reset || load === 'newest') {
    return { conversation: page.conversation, turns, earlier: page.earlier || null, skipped }
  }
  if (load === 'earlier') {
    const first = held.turns.length > 0 ? held.turns[0].id : Infinity
    return { ...held, turns: turns.filter((t) => t.id < first).concat(held.turns), earlier: page.earlier || null, skipped }
  }
  if (turns.length === 0) return { ...held, skipped }
  const from = turns[0].id
  return { ...held, turns: held.turns.filter((t) => t.id < from).concat(turns), skipped }
}

/** turnsQuery is the read a load makes: nothing held, or an empty refresh, reads the newest page. */
export function turnsQuery(held: HeldTurns | undefined, kind: TurnsLoad): { kind: TurnsLoad; query: TurnsParams } {
  let k = kind
  if (held === undefined || (k === 'refresh' && held.turns.length === 0)) k = 'newest'
  const query: TurnsParams = {}
  if (held !== undefined) {
    query.conversation = held.conversation
    if (k === 'earlier' && held.earlier !== null) query.before = String(held.earlier)
    if (k === 'refresh') query.after = String(held.turns[held.turns.length - 1].id)
  }
  return { kind: k, query }
}

/** A turn's label: an i18n key (with params), or text shown as it is. */
export interface TurnLabel {
  key?: string
  params?: Record<string, string>
  text?: string
}

export function turnLabel(turn: Turn): TurnLabel {
  switch (turn.from) {
    case 'you':
      return { key: 'agent.turns.you' }
    case 'plugin':
      return turn.name === '' ? { key: 'agent.turns.plugin' } : { text: turn.name }
    case 'peer':
      return turn.name === '' ? { key: 'agent.turns.peer' } : { key: 'agent.turns.peerNamed', params: { name: turn.name } }
    case 'task':
      return { key: 'agent.turns.task' }
    default:
      return { text: String(turn.from) }
  }
}

/** clock is a time as 24-hour hh:mm in the browser's zone, '' for none or one that does not parse. */
export function clock(iso: string): string {
  if (iso === '') return ''
  const t = Date.parse(iso)
  if (Number.isNaN(t)) return ''
  const d = new Date(t)
  const two = (n: number) => String(n).padStart(2, '0')
  return `${two(d.getHours())}:${two(d.getMinutes())}`
}
