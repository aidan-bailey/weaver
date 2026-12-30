// The slash commands of a loom session.

const COMMAND = /^\/[A-Za-z0-9_:-]{1,128}(?:\s|$)/

/** Whether loom takes the text for a slash command: the rule of the API's isLoomCommand (agent_session_sends.go). */
export function isLoomCommand(text: string): boolean {
  return COMMAND.test(text.trim())
}
