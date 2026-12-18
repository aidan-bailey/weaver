// The workflow editors' status draft: picking, creating, renaming and
// removing statuses before a save. Pure, so Vitest covers it; errors are
// i18n keys the component translates.

export type StatusCategory = 'todo' | 'in_progress' | 'done' | 'cancelled'

/** The categories the API accepts, in the order the editor offers them. */
export const STATUS_CATEGORIES: readonly StatusCategory[] = ['todo', 'in_progress', 'done', 'cancelled']

export const MAX_STATUS_NAME_LENGTH = 50

const STATUS_NAME_PATTERN = /^[a-z][a-z0-9_]*$/

export interface StatusDraft {
  name: string
  display_name: string
  category: StatusCategory
  position: number
}

export interface TransitionDraft {
  from_status: string
  to_status: string
  name: string
}

export interface WorkflowDraft {
  statuses: StatusDraft[]
  transitions: TransitionDraft[]
}

export interface NewStatusInput {
  name: string
  display_name: string
  category: StatusCategory
}

/** An i18n key under workflows.newStatus.* and its params. */
export interface DraftError {
  key: string
  params?: Record<string, string>
}

/** A status name for a display name: "Needs Info" → needs_info. */
export function nameFromDisplayName(displayName: string): string {
  return displayName
    .normalize('NFD')
    .replace(/[\u0300-\u036f]/g, '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '_')
    .replace(/^_+|_+$/g, '')
}

/**
 * Why a new status can't be added, or null. A name the pool already has is
 * refused: picking it keeps one category per name across workflows. A name
 * the workflow had when the editor opened keeps its category, since the API
 * checks no per-name category. An unloaded pool (undefined) refuses too, as
 * the pool names can't be checked without it.
 */
export function checkNewStatus(
  input: NewStatusInput,
  selected: readonly { name: string }[],
  pool: readonly { name: string }[] | undefined,
  opened: readonly { name: string; category: StatusCategory }[],
): DraftError | null {
  if (!input.display_name.trim()) return { key: 'workflows.newStatus.displayNameRequired' }
  if (input.name.length > MAX_STATUS_NAME_LENGTH || !STATUS_NAME_PATTERN.test(input.name)) {
    return { key: 'workflows.newStatus.nameInvalid' }
  }
  if (selected.some((s) => s.name === input.name)) {
    return { key: 'workflows.newStatus.nameTaken', params: { name: input.name } }
  }
  if (!pool) return { key: 'workflows.newStatus.poolNotLoaded' }
  if (pool.some((s) => s.name === input.name)) {
    return { key: 'workflows.newStatus.nameInPool', params: { name: input.name } }
  }
  if (opened.some((s) => s.name === input.name && s.category !== input.category)) {
    return { key: 'workflows.newStatus.nameWasCategory', params: { name: input.name } }
  }
  return null
}

/**
 * The refusal to show under the new-status form: a pool-not-loaded refusal
 * stops being true once the pool loads, so it is dropped then; any other
 * stays until the next edit.
 */
export function shownNewStatusError(
  error: DraftError | null,
  pool: readonly { name: string }[] | undefined,
): DraftError | null {
  if (error?.key === 'workflows.newStatus.poolNotLoaded' && pool) return null
  return error
}

export function addStatus(draft: WorkflowDraft, input: NewStatusInput): WorkflowDraft {
  return {
    statuses: [
      ...draft.statuses,
      { name: input.name, display_name: input.display_name.trim(), category: input.category, position: draft.statuses.length },
    ],
    transitions: draft.transitions,
  }
}

/** Sets a status's display name as typed; the save trims it. */
export function renameStatus(draft: WorkflowDraft, name: string, displayName: string): WorkflowDraft {
  return {
    statuses: draft.statuses.map((s) => (s.name === name ? { ...s, display_name: displayName } : s)),
    transitions: draft.transitions,
  }
}

/** Removes a status and the transitions that use it, and renumbers the rest. */
export function removeStatus(draft: WorkflowDraft, name: string): WorkflowDraft {
  return {
    statuses: draft.statuses
      .filter((s) => s.name !== name)
      .sort((a, b) => a.position - b.position)
      .map((s, i) => ({ ...s, position: i })),
    transitions: draft.transitions.filter((tr) => tr.from_status !== name && tr.to_status !== name),
  }
}

/** A pool chip's click: removes the status if selected, else adds a copy of it. */
export function togglePoolStatus(
  draft: WorkflowDraft,
  status: { name: string; display_name: string; category: StatusCategory },
): WorkflowDraft {
  if (draft.statuses.some((s) => s.name === status.name)) return removeStatus(draft, status.name)
  return addStatus(draft, status)
}

/** The name of the first status, by position, whose display name is blank. */
export function firstBlankDisplayName(statuses: readonly StatusDraft[]): string | null {
  const blank = [...statuses].sort((a, b) => a.position - b.position).find((s) => !s.display_name.trim())
  return blank?.name ?? null
}
