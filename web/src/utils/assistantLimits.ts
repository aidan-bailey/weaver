/** The range of assistant_max_chats and assistant_run_concurrency (model.AssistantLimitMin/Max in the API). */
export const ASSISTANT_LIMIT_MIN = 1
export const ASSISTANT_LIMIT_MAX = 16

export type LimitSave = { kind: 'none' } | { kind: 'delete' } | { kind: 'set'; value: number } | { kind: 'invalid' }

/**
 * What saving a limit field does: the trimmed text against the stored setting
 * (undefined when unset). Empty deletes the setting, which returns the limit
 * to its default; anything but a whole number in range is invalid.
 */
export function limitSave(draft: string, stored: number | undefined): LimitSave {
  const text = draft.trim()
  if (text === '') return stored === undefined ? { kind: 'none' } : { kind: 'delete' }
  if (!/^\d+$/.test(text)) return { kind: 'invalid' }
  const value = Number(text)
  if (value < ASSISTANT_LIMIT_MIN || value > ASSISTANT_LIMIT_MAX) return { kind: 'invalid' }
  return value === stored ? { kind: 'none' } : { kind: 'set', value }
}

/** A limit in force: the admin's setting, else its default. */
export function effectiveLimit(setting: number | undefined, fallback: number | undefined): number | undefined {
  return setting ?? fallback
}
