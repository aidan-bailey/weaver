import type { AgentSession } from '@/api/agentSessions'
import { agentBadge, type AgentBadge } from './agentSession'
import { sessionMeaning, type AgentMeaning } from './agentStatus'
import type { GraphNode, WorkItemGraph } from './workItemGraph'

/** What a node's agent mark says: its agent works, waits on the user, has finished, or is stalled. */
export type AgentMark = 'working' | 'waiting' | 'finished' | 'stalled'

/** Every mark, in the legend's order. */
export const AGENT_MARKS: readonly AgentMark[] = ['working', 'waiting', 'finished', 'stalled']

/**
 * Each mark's glyph code in the canvas's `agentGlyph` variable; 0 draws none. It lives here, not beside the
 * shader in `workItemGraphAgentLayer`, so the page chunk (which paints nodes) doesn't carry the shader's source.
 */
export const AGENT_GLYPH: Readonly<Record<AgentMark, number>> = { working: 1, waiting: 2, finished: 3, stalled: 4 }

/**
 * The mark for a meaning: working, waiting on a job and closing draw the working mark, an answer asked of
 * the user the waiting mark, a finished agent the finished mark, and an idle, stalled or unreachable one
 * the stalled mark; an ended session has none.
 */
export function agentMark(meaning: AgentMeaning): AgentMark | null {
  switch (meaning) {
    case 'working':
    case 'waiting':
    case 'closing':
      return 'working'
    case 'answer':
      return 'waiting'
    case 'finished':
      return 'finished'
    case 'idle':
    case 'stalled':
    case 'unreachable':
      return 'stalled'
    case 'ended':
      return null
  }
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
    out.set(node.id, { session, badge, mark: agentMark(sessionMeaning(session)) })
  }
  return out
}

/** Which rule makes a node ready to close: all its sub-items done, or its agent's branch merged and the agent finished. */
export type ReadyRule = 'subItems' | 'merged'

type Translate = (key: string, opts?: Record<string, unknown>) => string

/**
 * The merged rule: an open, loaded item whose session's branch is merged, whose session has ended or whose
 * agent reports done, with no unfinished sub-items. It reads the session, not the badge: the badge shows a
 * close in progress or a sync error ahead of done, and neither undoes a finished, merged session.
 */
export function mergedReady(node: GraphNode, agent: NodeAgent | undefined): boolean {
  if (node.standIn || (node.category !== 'todo' && node.category !== 'in_progress')) return false
  const session = agent?.session
  if (!session?.merged_at) return false
  const finished = !!session.ended_at || (session.session_group === 'your_turn' && session.verdict === 'done')
  if (!finished) return false
  return node.subItems === null || node.subItems.completed === node.subItems.total
}

/** Which rule makes a node ready to close: the sub-items rule first, else the merged rule; null for neither. */
export function readyRule(node: GraphNode, agent: NodeAgent | undefined): ReadyRule | null {
  if (node.readyToClose) return 'subItems'
  return mergedReady(node, agent) ? 'merged' : null
}

/** The nodes only the merged rule makes ready, by ID: the canvas's input beside the marks. */
export function mergedReadyNodes(graph: WorkItemGraph, agents: ReadonlyMap<string, NodeAgent>): Set<string> {
  const out = new Set<string>()
  for (const [id, agent] of agents) {
    const node = graph.nodes.get(id)
    if (node && readyRule(node, agent) === 'merged') out.add(id)
  }
  return out
}

/** The words for the rule that made a node ready to close. */
export function readyLine(rule: ReadyRule, t: Translate): string {
  return t(`workitems.graph.ready.${rule}`)
}

/** "<branch> · Merged <date>" or "<branch> · Not merged yet"; null for a session with no branch. */
export function branchLine(session: AgentSession, t: Translate, formatDate: (iso: string) => string): string | null {
  if (!session.branch) return null
  return session.merged_at
    ? t('workitems.graph.branch.merged', { branch: session.branch, date: formatDate(session.merged_at) })
    : t('workitems.graph.branch.notMerged', { branch: session.branch })
}

/** "Merged <date>" or "Not merged yet", without the branch (the zoom card's short form); null for a session with no branch. */
export function mergeState(session: AgentSession, t: Translate, formatDate: (iso: string) => string): string | null {
  if (!session.branch) return null
  return session.merged_at
    ? t('workitems.graph.mergeState.merged', { date: formatDate(session.merged_at) })
    : t('workitems.graph.mergeState.notMerged')
}

/** The marked nodes' marks, by node ID. */
export function marksByNode(agents: ReadonlyMap<string, NodeAgent>): Map<string, AgentMark> {
  const out = new Map<string, AgentMark>()
  for (const [id, agent] of agents) if (agent.mark) out.set(id, agent.mark)
  return out
}

/** Each mark's glyph in a 64 × 64 box, drawn in `currentColor`; `layerAgentMark` draws the same shapes. */
const GLYPHS: Record<AgentMark, string> = {
  working: '<path d="M20 8 L56 32 L20 56 Z" fill="currentColor"/>',
  waiting:
    '<path d="M19 22 A13 13 0 1 1 38.5 33.3 L32 39 V44" fill="none" stroke="currentColor" stroke-width="10" stroke-linecap="round" stroke-linejoin="round"/>' +
    '<circle cx="32" cy="55" r="6" fill="currentColor"/>',
  finished:
    '<path d="M10 34 L25 49 L54 16" fill="none" stroke="currentColor" stroke-width="10" stroke-linecap="round" stroke-linejoin="round"/>',
  stalled:
    '<rect x="14" y="8" width="13" height="48" rx="3" fill="currentColor"/><rect x="37" y="8" width="13" height="48" rx="3" fill="currentColor"/>',
}

/** A mark's glyph as an image URL, drawn in `color`: the legend's swatch of what the canvas draws. */
export function agentMarkImage(mark: AgentMark, color = '#000000'): string {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="64" height="64" viewBox="0 0 64 64" color="${color}">${GLYPHS[mark]}</svg>`
  return `data:image/svg+xml;base64,${btoa(svg)}`
}
