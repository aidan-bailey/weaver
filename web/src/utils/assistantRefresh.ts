import type { AssistantEvent } from '@/api/assistantTypes'

/** Weaver MCP tools that only read, by the prefix of their name. */
const READ_PREFIXES = ['get_', 'list_', 'search_', 'download_', 'whoami', 'inbox_count']

/** A tool's bare name, without Claude Code's `mcp__<server>__` prefix. */
function bareToolName(tool: string): string {
  return tool.replace(/^mcp__.+?__/, '')
}

/**
 * Whether an assistant event may have changed Weaver data the open pages show,
 * so their cached queries must refetch: a tool that writes finishing without an
 * error, or the end of a turn (a catch-all for anything the first missed).
 */
export function assistantEventChangesData(e: AssistantEvent): boolean {
  if (e.type === 'turn_done') return true
  if (e.type !== 'tool_finished' || e.is_error || !e.tool) return false
  const name = bareToolName(e.tool)
  return !READ_PREFIXES.some((p) => name.startsWith(p))
}
