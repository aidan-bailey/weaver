// What an approval card for save_workflow shows: the tool's input parsed into
// the statuses and transitions it adds, changes or removes, and the transitions
// whose actions it would delete. Pure: it imports only a pure helper, so a unit
// test can load it without the API client. The card renders from the input
// alone and looks nothing up: the workflow and every status and transition show
// as the model named them, and no part of the input reaches a query or an API
// path. A value is not checked against the rule lists (categories, name
// pattern, limits): the server judges them, and the card shows what the model
// sent. The parser reads the input as the tool binds it: a JSON null is absent
// (Go binds it as a nil pointer, false or a nil slice), and a key the tool
// doesn't take, in any case, makes the input unreadable (the tool refuses it,
// and encoding/json would otherwise bind `Statuses` as `statuses`).
import type { TFunction } from 'i18next'
import { bareToolName } from './assistantRefresh'

/** The one tool that creates or edits a system workflow. Deleting one is `delete`'s, drawn by the batch list. */
export const SAVE_WORKFLOW = 'save_workflow'

export type StatusChange = { name: string; display_name?: string; category?: string; position?: number; remove: boolean }
export type TransitionChange = { from: string; to: string; name?: string; remove: boolean }

export type WorkflowSave = {
  mode: 'create' | 'edit'
  /** As the model named it (edit only). */
  workflow?: string
  name?: string
  /** The empty string means the description is cleared. */
  description?: string
  /** Whether agent sessions move the workflow's items; false switches it off. */
  agentMovesItems?: boolean
  /** The status a merged pull request moves its items to; the empty string clears it. */
  mergedStatus?: string
  statuses: StatusChange[]
  transitions: TransitionChange[]
  dropsActionsOn: string[]
  removesStatus: boolean
}

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v)
}

function isName(v: unknown): v is string {
  return typeof v === 'string' && v.trim() !== ''
}

// An optional field: absent or null is fine, present must pass `ok`.
function optional(o: Record<string, unknown>, key: string, ok: (v: unknown) => boolean): boolean {
  return !(key in o) || o[key] == null || ok(o[key])
}

// The keys the tool takes, exactly (mcp/tool_save_workflow.go's saveWorkflowKeys).
export const SAVE_KEYS = ['workflow', 'name', 'description', 'agent_moves_items', 'merged_status', 'statuses', 'transitions', 'drops_actions_on']
const STATUS_KEYS = ['name', 'display_name', 'category', 'position', 'remove']
const TRANSITION_KEYS = ['from', 'to', 'name', 'remove']

function onlyKeys(o: Record<string, unknown>, keys: string[]): boolean {
  return Object.keys(o).every((k) => keys.includes(k))
}

const isString = (v: unknown) => typeof v === 'string'
const isBool = (v: unknown) => typeof v === 'boolean'
const isPosition = (v: unknown) => typeof v === 'number' && Number.isInteger(v) && v >= 0

function parseStatus(v: unknown): StatusChange | null {
  if (!isRecord(v) || !onlyKeys(v, STATUS_KEYS) || !isName(v.name)) return null
  if (!optional(v, 'display_name', isString) || !optional(v, 'category', isString)) return null
  if (!optional(v, 'position', isPosition) || !optional(v, 'remove', isBool)) return null
  return {
    name: v.name,
    ...(v.display_name != null && { display_name: v.display_name as string }),
    ...(v.category != null && { category: v.category as string }),
    ...(v.position != null && { position: v.position as number }),
    remove: v.remove === true,
  }
}

function parseTransition(v: unknown): TransitionChange | null {
  if (!isRecord(v) || !onlyKeys(v, TRANSITION_KEYS) || !isName(v.from) || !isName(v.to)) return null
  if (!optional(v, 'name', isString) || !optional(v, 'remove', isBool)) return null
  return {
    from: v.from,
    to: v.to,
    ...(v.name != null && { name: v.name as string }),
    remove: v.remove === true,
  }
}

function parseList<T>(input: Record<string, unknown>, key: string, one: (v: unknown) => T | null): T[] | null {
  const raw = input[key]
  if (raw == null) return []
  if (!Array.isArray(raw)) return null
  const out: T[] = []
  for (const el of raw) {
    const parsed = one(el)
    if (!parsed) return null
    out.push(parsed)
  }
  return out
}

/**
 * The save_workflow call an approval asks for, or null when the tool is another
 * one or its input is not of the tool's shape (the card then shows the summary
 * line).
 */
export function parseWorkflowSave(tool: string, input: unknown): WorkflowSave | null {
  if (bareToolName(tool) !== SAVE_WORKFLOW || !isRecord(input) || !onlyKeys(input, SAVE_KEYS)) return null
  if (!optional(input, 'workflow', isString)) return null
  if (!optional(input, 'name', isName) || !optional(input, 'description', isString)) return null
  if (!optional(input, 'agent_moves_items', isBool) || !optional(input, 'merged_status', isString)) return null

  const statuses = parseList(input, 'statuses', parseStatus)
  const transitions = parseList(input, 'transitions', parseTransition)
  if (!statuses || !transitions) return null

  const drops = input.drops_actions_on ?? []
  if (!Array.isArray(drops) || !drops.every(isString)) return null

  // An empty workflow is the tool's "omit to create".
  const workflow = typeof input.workflow === 'string' && input.workflow.trim() !== '' ? input.workflow : undefined
  const mode = workflow === undefined ? 'create' : 'edit'
  const name = typeof input.name === 'string' ? input.name : undefined
  const description = typeof input.description === 'string' ? input.description : undefined
  const agentMovesItems = typeof input.agent_moves_items === 'boolean' ? input.agent_moves_items : undefined
  const mergedStatus = typeof input.merged_status === 'string' ? input.merged_status : undefined

  if (mode === 'create') {
    // A create has nothing to remove, so a card for one would mislead.
    if (name === undefined) return null
    if (statuses.some((s) => s.remove) || transitions.some((tr) => tr.remove)) return null
    // The tool refuses a create that lists actions to drop, so the card shows no block for it.
    if (drops.length > 0) return null
  } else if (
    name === undefined &&
    description === undefined &&
    agentMovesItems === undefined &&
    mergedStatus === undefined &&
    statuses.length === 0 &&
    transitions.length === 0
  ) {
    return null
  }

  return {
    mode,
    ...(workflow !== undefined && { workflow }),
    ...(name !== undefined && { name }),
    ...(description !== undefined && { description }),
    ...(agentMovesItems !== undefined && { agentMovesItems }),
    ...(mergedStatus !== undefined && { mergedStatus }),
    statuses,
    transitions,
    dropsActionsOn: drops as string[],
    removesStatus: statuses.some((s) => s.remove),
  }
}

/**
 * The drops_actions_on list of a save_workflow call, read from the exact key
 * alone, or none when the tool is another one, the value is not a list of
 * strings, or no workflow is named (a create, which the tool refuses). The
 * card shows it under the summary line when the rest of the input can't be
 * parsed, so a call that deletes actions always names them.
 */
export function dropsOf(tool: string, input: unknown): string[] {
  if (bareToolName(tool) !== SAVE_WORKFLOW || !isRecord(input) || !isName(input.workflow)) return []
  const drops = input.drops_actions_on
  return Array.isArray(drops) && drops.every(isString) ? (drops as string[]) : []
}

// A category the app has no label for shows as the model sent it: the server
// judges validity, not the card.
const categoryLabel = (t: TFunction, c: string) => t(`global.categories.${c}`, { defaultValue: c })

/**
 * A status entry as the card lists it: "display name (name, category)", from the
 * fields the entry gives, and the position after it, shown 1-based (the tool's
 * is 0-based). An entry that gives only its name shows only that.
 */
export function changedStatusLabel(t: TFunction, s: StatusChange): string {
  const details: string[] = []
  if (s.display_name !== undefined && s.display_name !== s.name) details.push(s.name)
  if (s.category !== undefined) details.push(categoryLabel(t, s.category))
  const head = s.display_name || s.name
  const label = details.length > 0 ? `${head} (${details.join(', ')})` : head
  return s.position !== undefined ? `${label}, ${t('assistant.workflowCard.position', { n: s.position + 1 })}` : label
}

/** A transition entry as the card lists it: "from → to", then its name in quotes, or "(cleared)" for an empty one. */
export function changedTransitionLabel(t: TFunction, tr: TransitionChange): string {
  const label = `${tr.from} → ${tr.to}`
  if (tr.name === undefined) return label
  return tr.name === '' ? `${label} (${t('assistant.workflowCard.cleared')})` : `${label} “${tr.name}”`
}
