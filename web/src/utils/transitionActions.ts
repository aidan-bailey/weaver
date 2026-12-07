/**
 * Client-side copy of the transition action rules the server enforces in
 * api/internal/service/transition_action.go, so the admin UI can flag a bad
 * action before saving. The server stays the authority: keep these tables in
 * step with api/internal/model/transition_action.go.
 *
 * This module must stay free of `@/api/client` (directly or through imports)
 * so unit tests can import it.
 */
import type {
  ContextField,
  SessionPolicy,
  TransitionActionType,
} from '@/api/transitionActionTypes'

export const ACTION_TYPES: readonly TransitionActionType[] = ['start_session', 'prompt_session', 'end_session']

export const CONTEXT_FIELDS: readonly ContextField[] = [
  'title',
  'description',
  'comments',
  'repositories',
  'relations',
  'labels',
  'sub_items',
]

/** Placeholders for the item's scalar fields and the transition being taken. */
export const ITEM_PLACEHOLDERS: readonly string[] = [
  'display_id',
  'type',
  'status',
  'priority',
  'from_status',
  'to_status',
  'project_key',
  'url',
]

/** Every name a prompt may use as `{{name}}`. */
export const PLACEHOLDERS: readonly string[] = [...CONTEXT_FIELDS, ...ITEM_PLACEHOLDERS]

export const MAX_PROMPT_LENGTH = 20000

export const POLICIES_BY_TYPE: Readonly<Record<TransitionActionType, readonly SessionPolicy[]>> = {
  start_session: ['new', 'reuse_or_new'],
  prompt_session: ['reuse', 'reuse_or_new'],
  end_session: ['end'],
}

const DEFAULT_POLICY: Readonly<Record<TransitionActionType, SessionPolicy>> = {
  start_session: 'reuse_or_new',
  prompt_session: 'reuse_or_new',
  end_session: 'end',
}

export function defaultPolicy(type: TransitionActionType): SessionPolicy {
  return DEFAULT_POLICY[type]
}

/** Keeps the current policy when the new type allows it, else falls back to the default. */
export function policyAfterTypeChange(type: TransitionActionType, current: SessionPolicy): SessionPolicy {
  return POLICIES_BY_TYPE[type].includes(current) ? current : defaultPolicy(type)
}

export function promptRequired(type: TransitionActionType): boolean {
  return type !== 'end_session'
}

/** Length in code points, which is how the server counts a prompt's runes. */
export function promptLength(prompt: string): number {
  return Array.from(prompt).length
}

export type PromptProblem = { kind: 'malformed' } | { kind: 'unknown'; name: string }

export type PromptError = { kind: 'required' } | { kind: 'too_long' } | PromptProblem

/** Mirrors validatePromptTemplate on the server: every `{{ name }}` must name a known placeholder, and no `{{` or `}}` may be unpaired. */
export function validatePrompt(prompt: string): PromptProblem | null {
  let rest = prompt
  for (;;) {
    const open = rest.indexOf('{{')
    const text = open >= 0 ? rest.slice(0, open) : rest
    if (text.includes('}}')) return { kind: 'malformed' }
    if (open < 0) return null
    rest = rest.slice(open + 2)
    const end = rest.indexOf('}}')
    if (end < 0 || /[{}]/.test(rest.slice(0, end))) return { kind: 'malformed' }
    const name = rest.slice(0, end).trim()
    if (!PLACEHOLDERS.includes(name)) return { kind: 'unknown', name }
    rest = rest.slice(end + 2)
  }
}

/**
 * Checks a prompt in the server's order: blank, then length, then placeholders.
 * A blank prompt is an error only where promptRequired; the length check uses the untrimmed prompt.
 */
export function promptError(type: TransitionActionType, prompt: string): PromptError | null {
  if (prompt.trim() === '') return promptRequired(type) ? { kind: 'required' } : null
  if (promptLength(prompt) > MAX_PROMPT_LENGTH) return { kind: 'too_long' }
  return validatePrompt(prompt)
}

const PLACEHOLDER_RE = /\{\{([^{}]*)\}\}/g

/** The known placeholder names a prompt uses, once each, in first-use order. */
export function placeholdersUsed(prompt: string): string[] {
  const used: string[] = []
  for (const match of prompt.matchAll(PLACEHOLDER_RE)) {
    const name = match[1].trim()
    if (PLACEHOLDERS.includes(name) && !used.includes(name)) used.push(name)
  }
  return used
}

function isContextField(name: string): name is ContextField {
  return (CONTEXT_FIELDS as readonly string[]).includes(name)
}

/** Context-field placeholders the prompt uses while their field is not ticked. */
export function untickedContextFields(prompt: string, ticked: readonly string[]): ContextField[] {
  return placeholdersUsed(prompt).filter(
    (name): name is ContextField => isContextField(name) && !ticked.includes(name),
  )
}

/** Inserts `{{name}}` over the selection, returning the new text and where the cursor lands. */
export function insertPlaceholder(
  text: string,
  selStart: number,
  selEnd: number,
  name: string,
): { text: string; cursor: number } {
  const token = `{{${name}}}`
  const before = text.slice(0, selStart)
  const after = text.slice(selEnd)
  return { text: before + token + after, cursor: before.length + token.length }
}

/** Moves the id at `index` one place by `delta`, returning a new array; a move past either end changes nothing. */
export function moveId<T>(ids: readonly T[], index: number, delta: -1 | 1): T[] {
  const next = [...ids]
  const target = index + delta
  if (index < 0 || index >= next.length || target < 0 || target >= next.length) return next
  const moved = next[index]
  next[index] = next[target]
  next[target] = moved
  return next
}

export interface TransitionPair {
  from_status: string
  to_status: string
}

function pairKey(pair: TransitionPair): string {
  return JSON.stringify([pair.from_status, pair.to_status])
}

/** The original transitions whose from→to pair no draft keeps. */
export function droppedTransitions<T extends TransitionPair>(
  original: readonly T[],
  drafts: readonly TransitionPair[],
): T[] {
  const kept = new Set(drafts.map(pairKey))
  return original.filter((transition) => !kept.has(pairKey(transition)))
}

export interface DropWarning<T> {
  transition: T
  /** The number of actions the dropped transition carries, or null when unknown. */
  count: number | null
}

/** Warns for each dropped transition that carries actions, or whose action count is still unknown. */
export function dropWarnings<T extends TransitionPair & { id: string }>(
  original: readonly T[],
  drafts: readonly TransitionPair[],
  counts: Readonly<Record<string, number | undefined>>,
): DropWarning<T>[] {
  const warnings: DropWarning<T>[] = []
  for (const transition of droppedTransitions(original, drafts)) {
    const count = counts[transition.id]
    if (count === 0) continue
    warnings.push({ transition, count: count ?? null })
  }
  return warnings
}

/** The first non-blank line of a prompt, trimmed; '' when there is none. */
export function promptSummary(prompt: string | null): string {
  return (prompt ?? '').split('\n').map((line) => line.trim()).find((line) => line !== '') ?? ''
}

/**
 * True when an action other than `editingId` already posts its output as a
 * comment. A transition may have at most one such action, and a disabled one
 * still counts. Pass `null` as `editingId` when adding a new action.
 */
export function postOutputTaken(
  actions: readonly { id: string; post_output_as_comment: boolean }[],
  editingId: string | null,
): boolean {
  return actions.some((a) => a.id !== editingId && a.post_output_as_comment)
}
