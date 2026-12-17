import type { ViaAgent } from '@/api/workitems'

/**
 * The name to show in a via-agent mark, trimmed, or null when there is no
 * mark: a name that is not a string, or is blank after trimming, draws none,
 * as the MCP server's comment and history lines do.
 */
function agentName(name: unknown): string | null {
  if (typeof name !== 'string') return null
  const trimmed = name.trim()
  return trimmed === '' ? null : trimmed
}

/**
 * The name of the assistant agent whose request wrote an event, from the
 * event's metadata (`via_agent_name`, stored when the event was written), or
 * null when no agent did.
 */
export function eventViaAgentName(metadata: Record<string, unknown> | null | undefined): string | null {
  return agentName(metadata?.via_agent_name)
}

/**
 * The name of the assistant agent a comment came through (its `via_agent`),
 * or null when none did or the agent has no name to show.
 */
export function commentViaAgentName(via: ViaAgent | null | undefined): string | null {
  return agentName(via?.name)
}
