import type { AgentSession } from '@/api/agentSessions'
import { agentBadge, type AgentBadge } from './agentSession'
import type { WorkItemGraph } from './workItemGraph'

/** What a node's agent mark says: its agent works, waits on the user, has finished, or is stalled. */
export type AgentMark = 'working' | 'waiting' | 'finished' | 'stalled'

/** Every mark, in the legend's order. */
export const AGENT_MARKS: readonly AgentMark[] = ['working', 'waiting', 'finished', 'stalled']

const MARKS: Record<AgentBadge, AgentMark | null> = {
  starting: 'working',
  working: 'working',
  closing: 'working',
  needs_you: 'waiting',
  your_turn: 'waiting',
  done: 'finished',
  paused: 'stalled',
  sync_error: 'stalled',
  ended: null,
}

/** The mark for a session's badge; an ended session has none. */
export function agentMark(badge: AgentBadge): AgentMark | null {
  return MARKS[badge]
}

/** A node's agent session, its badge and its mark (null for an ended session). */
export interface NodeAgent {
  session: AgentSession
  badge: AgentBadge
  mark: AgentMark | null
}

/**
 * Joins the sessions (by work item ID) to the graph's nodes. A stand-in is drawn only because a line
 * reaches it, so it gets none, whatever the sessions hold for it.
 */
export function nodeAgents(graph: WorkItemGraph, sessions: ReadonlyMap<string, AgentSession>): Map<string, NodeAgent> {
  const out = new Map<string, NodeAgent>()
  if (sessions.size === 0) return out
  for (const node of graph.nodes.values()) {
    if (node.standIn) continue
    const session = sessions.get(node.id)
    if (!session) continue
    const badge = agentBadge(session)
    out.set(node.id, { session, badge, mark: agentMark(badge) })
  }
  return out
}

/** The marked nodes' marks, by node ID. */
export function marksByNode(agents: ReadonlyMap<string, NodeAgent>): Map<string, AgentMark> {
  const out = new Map<string, AgentMark>()
  for (const [id, agent] of agents) if (agent.mark) out.set(id, agent.mark)
  return out
}

/** Each mark's glyph in a 64 × 64 box, drawn in `currentColor`. */
const GLYPHS: Record<AgentMark, string> = {
  working: '<path d="M20 8 L56 32 L20 56 Z" fill="currentColor"/>',
  waiting:
    '<path d="M19 22 A13 13 0 1 1 38.5 33.3 C35 35.5 32 37.5 32 42 V44" fill="none" stroke="currentColor" stroke-width="10" stroke-linecap="round" stroke-linejoin="round"/>' +
    '<circle cx="32" cy="55" r="6" fill="currentColor"/>',
  finished:
    '<path d="M10 34 L25 49 L54 16" fill="none" stroke="currentColor" stroke-width="10" stroke-linecap="round" stroke-linejoin="round"/>',
  stalled:
    '<rect x="14" y="8" width="13" height="48" rx="3" fill="currentColor"/><rect x="37" y="8" width="13" height="48" rx="3" fill="currentColor"/>',
}

/**
 * A mark's glyph as an image URL. The canvas colours the glyph itself (only its alpha counts there),
 * and the legend draws it in `color`. The SVG has a definite size, which the canvas's image loader
 * needs, and a base64 `data:` URL leaves its file-extension sniffing nothing to misread.
 */
export function agentMarkImage(mark: AgentMark, color = '#000000'): string {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64" color="${color}">${GLYPHS[mark]}</svg>`
  return `data:image/svg+xml;base64,${btoa(svg)}`
}
