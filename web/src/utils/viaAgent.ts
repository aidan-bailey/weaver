/**
 * The name of the assistant agent whose request wrote an event, from the
 * event's metadata (`via_agent_name`, stored when the event was written), or
 * null when no agent did.
 */
export function eventViaAgentName(metadata: Record<string, unknown> | null | undefined): string | null {
  const name = metadata?.via_agent_name
  if (typeof name !== 'string' || name.trim() === '') return null
  return name
}
