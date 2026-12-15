import type { AssistantEvent } from '@/api/assistantTypes'

/**
 * The name prefixes of the Weaver MCP tools that only read. The naming rule of
 * `mcp/toolset.json` gives every read tool one of them and no other tool any.
 */
export const READ_PREFIXES: readonly string[] = ['get_', 'find_', 'read_', 'search_']

/**
 * The write tools that run without asking and change no Weaver data: they have
 * no approval card, and their finish refetches nothing. `mcp/toolset.json`
 * marks them `no_ask`, and `assistantToolset.test.ts` holds this list to it.
 * `show_screen` stores a screen on the chat.
 */
export const NO_ASK_WRITE_TOOLS: readonly string[] = ['show_screen']

/** A tool's bare name, without Claude Code's `mcp__<server>__` prefix. */
export function bareToolName(tool: string): string {
  return tool.replace(/^mcp__.+?__/, '')
}

/** Whether a Weaver MCP tool only reads, by its name. */
export function isReadTool(tool: string): boolean {
  const name = bareToolName(tool)
  return READ_PREFIXES.some((p) => name.startsWith(p))
}

/**
 * Whether an assistant event may have changed Weaver data the open pages show,
 * so their cached queries must refetch: a tool that writes (a no-ask write tool
 * such as show_screen aside) finishing without an error, or the end of a turn (a catch-all for anything the first missed).
 */
export function assistantEventChangesData(e: AssistantEvent): boolean {
  if (e.type === 'turn_done') return true
  if (e.type !== 'tool_finished' || e.is_error || !e.tool) return false
  const name = bareToolName(e.tool)
  return !isReadTool(name) && !NO_ASK_WRITE_TOOLS.includes(name)
}
