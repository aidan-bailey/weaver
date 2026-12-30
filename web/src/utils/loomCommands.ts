// The slash commands of a loom session.
import type { LoomCommand } from '@/api/loomTypes'
import type { CommandEntry } from '@/components/chat/CommandPicker'

/** A character a command's name may hold. */
export const LOOM_COMMAND_CHARS = /[A-Za-z0-9_:-]/

const COMMAND = /^\/[A-Za-z0-9_:-]{1,128}(?:\s|$)/

/** Whether loom takes the text for a slash command: the rule of the API's isLoomCommand (agent_session_sends.go). */
export function isLoomCommand(text: string): boolean {
  return COMMAND.test(text.trim())
}

/**
 * The picker's list for a typed query: the commands a chat may run, each name once, in loom's order; first the one whose
 * whole name it is, then those whose name starts with it, then, marked `loose`, those that match elsewhere in the name or
 * in the description. The whole name of a command a chat may not run gives none: Enter then sends it, and loom says why
 * not. `needsArgument` is the note of a command that doesn't run without one.
 */
export function commandEntries(commands: LoomCommand[], query: string, needsArgument: string): CommandEntry[] {
  const needle = query.toLowerCase()
  const typed = commands.find(({ name }) => name === query) ?? commands.find(({ name }) => name.toLowerCase() === needle)
  if (typed && !typed.runnable) return []
  const seen = new Set<string>()
  const first: CommandEntry[] = []
  const rest: CommandEntry[] = []
  for (const { name, description, args, runnable } of typed ? [typed, ...commands] : commands) {
    if (!runnable || seen.has(name)) continue
    seen.add(name)
    const lower = name.toLowerCase()
    const entry: CommandEntry = { command: `/${name}`, description }
    if (args === 'required') entry.note = needsArgument
    if (lower.startsWith(needle)) first.push(entry)
    else if (lower.includes(needle) || description.toLowerCase().includes(needle)) rest.push({ ...entry, loose: true })
  }
  return [...first, ...rest]
}
