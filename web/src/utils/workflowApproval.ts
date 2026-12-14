// What an approval card for save_workflow shows: the tool's input parsed into
// the statuses and transitions it adds, changes or removes, and the transitions
// whose actions it would delete. Pure: it imports only a pure helper, so a unit
// test can load it without the API client. The card renders from the input
// alone and looks nothing up: the workflow and every status and transition show
// as the model named them, and no part of the input reaches a query or an API
// path. A value is not checked against the rule lists (categories, name
// pattern, limits): the server judges them, and the card shows what the model
// sent.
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

// An optional field: absent is fine, present must pass `ok`.
function optional(o: Record<string, unknown>, key: string, ok: (v: unknown) => boolean): boolean {
  return !(key in o) || ok(o[key])
}

const isString = (v: unknown) => typeof v === 'string'
const isBool = (v: unknown) => typeof v === 'boolean'
const isPosition = (v: unknown) => typeof v === 'number' && Number.isInteger(v) && v >= 0

function parseStatus(v: unknown): StatusChange | null {
  if (!isRecord(v) || !isName(v.name)) return null
  if (!optional(v, 'display_name', isString) || !optional(v, 'category', isString)) return null
  if (!optional(v, 'position', isPosition) || !optional(v, 'remove', isBool)) return null
  return {
    name: v.name,
    ...('display_name' in v && { display_name: v.display_name as string }),
    ...('category' in v && { category: v.category as string }),
    ...('position' in v && { position: v.position as number }),
    remove: v.remove === true,
  }
}

function parseTransition(v: unknown): TransitionChange | null {
  if (!isRecord(v) || !isName(v.from) || !isName(v.to)) return null
  if (!optional(v, 'name', isString) || !optional(v, 'remove', isBool)) return null
  return {
    from: v.from,
    to: v.to,
    ...('name' in v && { name: v.name as string }),
    remove: v.remove === true,
  }
}

function parseList<T>(input: Record<string, unknown>, key: string, one: (v: unknown) => T | null): T[] | null {
  if (!(key in input)) return []
  const raw = input[key]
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
  if (bareToolName(tool) !== SAVE_WORKFLOW || !isRecord(input)) return null
  if (!optional(input, 'workflow', isString)) return null
  if (!optional(input, 'name', isName) || !optional(input, 'description', isString)) return null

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

  if (mode === 'create') {
    // A create has nothing to remove, so a card for one would mislead.
    if (name === undefined) return null
    if (statuses.some((s) => s.remove) || transitions.some((tr) => tr.remove)) return null
  } else if (name === undefined && description === undefined && statuses.length === 0 && transitions.length === 0) {
    return null
  }

  return {
    mode,
    ...(workflow !== undefined && { workflow }),
    ...(name !== undefined && { name }),
    ...(description !== undefined && { description }),
    statuses,
    transitions,
    dropsActionsOn: drops as string[],
    removesStatus: statuses.some((s) => s.remove),
  }
}
