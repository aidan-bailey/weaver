import en from '@/i18n/en.json'

/** A translator as `t` from `useTranslation` is: a key and options in, text out. */
export type StatusTranslateFn = (key: string, params?: Record<string, unknown>) => string

const englishLabels: Record<string, string> = en

export const CATEGORY_COLORS: Record<string, 'blue' | 'indigo' | 'green' | 'gray'> = {
  todo: 'blue',
  in_progress: 'indigo',
  done: 'green',
  cancelled: 'gray',
}

/**
 * A status's display text. A display name the workflow chose (Dev Workflow's "Implement" on `in_progress`) is
 * shown as written; a default one (none, the status's key, or the app's English label, which is what the
 * seeded workflows store) is translated, falling back to the display name and then the key.
 */
export function statusText(t: StatusTranslateFn, name: string, displayName?: string | null): string {
  const key = `workitems.statuses.${name}`
  if (displayName && displayName !== name && displayName !== englishLabels[key]) return displayName
  return t(key, { defaultValue: displayName || name })
}

/** A status's display text, from its display name in `statuses`; see `statusText`. */
export function statusLabel(
  t: StatusTranslateFn,
  name: string,
  statuses: readonly { name: string; display_name?: string | null }[],
): string {
  return statusText(t, name, statuses.find((s) => s.name === name)?.display_name)
}

export function transitionLabel(
  t: StatusTranslateFn,
  from: string,
  to: string,
  statuses: readonly { name: string; display_name?: string | null }[],
): string {
  return `${statusLabel(t, from, statuses)} → ${statusLabel(t, to, statuses)}`
}
