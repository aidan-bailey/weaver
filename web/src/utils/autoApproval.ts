// The refusal reasons of an unattended run (api/internal/assistant/unattended.go's RunRefused*).
const AUTO_REASONS = new Set(['fields', 'unknown_field', 'comment_edit', 'tool', 'input', 'malformed', 'read_only', 'other_item'])

/** The reason when the card has a line for it, else '': the card then shows the outcome alone. */
export function autoReason(reason: unknown): string {
  return typeof reason === 'string' && AUTO_REASONS.has(reason) ? reason : ''
}

/**
 * The rule's reason to show on an auto approval's line: a denied one's, when the card has a line for it. An
 * approval that timed out or was cancelled shows its outcome alone, since the rule's answer never took effect.
 */
export function autoRefusalReason(outcome: string | undefined, reason: unknown): string {
  return (outcome || 'denied') === 'denied' ? autoReason(reason) : ''
}

/** The reason's params with only string values: the model's tool input can reach them, so anything else is left out. */
export function stringParams(params: unknown): Record<string, string> {
  const out: Record<string, string> = {}
  if (params && typeof params === 'object') {
    for (const [k, v] of Object.entries(params)) out[k] = typeof v === 'string' ? v : ''
  }
  return out
}
