import type { TFunction } from 'i18next'

export const CATEGORY_COLORS: Record<string, 'blue' | 'indigo' | 'green' | 'gray'> = {
  todo: 'blue',
  in_progress: 'indigo',
  done: 'green',
  cancelled: 'gray',
}

/** A status's display text: its translation when the app has one, else the workflow's own display name. */
export function statusLabel(
  t: TFunction,
  name: string,
  statuses: readonly { name: string; display_name: string }[],
): string {
  const status = statuses.find((s) => s.name === name)
  return t(`workitems.statuses.${name}`, { defaultValue: status?.display_name ?? name })
}

export function transitionLabel(
  t: TFunction,
  from: string,
  to: string,
  statuses: readonly { name: string; display_name: string }[],
): string {
  return `${statusLabel(t, from, statuses)} → ${statusLabel(t, to, statuses)}`
}
