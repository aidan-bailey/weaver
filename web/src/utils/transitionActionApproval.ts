// What an approval card for save_transition_actions shows: the tool's input
// parsed into the actions it creates or changes and the order it sets. Pure: it
// imports only types and a pure helper, so a unit test can load it without the
// API client. The card renders from the input alone and looks nothing up:
// workflow and transition show as the model named them (names or IDs), and no
// part of the input reaches a query or an API path. Prompt text is never
// altered or escaped here; the card renders it as plain preformatted text.
import type { TransitionActionInput, TransitionActionPatch } from '@/api/transitionActionTypes'
import { bareToolName } from './assistantRefresh'

/** The one tool that writes a transition's actions. Deleting one is `delete`'s, drawn by the batch list. */
export const SAVE_TRANSITION_ACTIONS = 'save_transition_actions'

/** An action's fields as the model sent them: the type is any string, as the server judges it. */
export type CardFields = Omit<TransitionActionInput, 'action_type'> & { action_type: string }
export type CardPatch = Omit<TransitionActionPatch, 'action_type'> & { action_type?: string }

export type ActionEdit =
  | { kind: 'create'; fields: CardFields }
  | { kind: 'update'; id: string; patch: CardPatch }
  | { kind: 'enable' | 'disable'; id: string }

export type TransitionActionsSave = {
  workflow: string
  transition: string
  actions: ActionEdit[]
  /** The transition's action IDs in their new order, when the call reorders. */
  order?: string[]
}

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v)
}

function isName(v: unknown): v is string {
  return typeof v === 'string' && v.trim() !== ''
}

// The settable fields of an action, read from one element of `actions`. Only
// keys the element holds appear in the result. A field of the wrong type makes
// the whole result null, never a partial one. Values are not checked against
// the rule lists: the server judges them, and the card shows what the model
// sent.
function parseFields(input: Record<string, unknown>): CardPatch | null {
  const out: Record<string, unknown> = {}
  if ('action_type' in input) {
    if (typeof input.action_type !== 'string') return null
    out.action_type = input.action_type
  }
  if ('session_policy' in input) {
    if (typeof input.session_policy !== 'string') return null
    out.session_policy = input.session_policy
  }
  if ('agent' in input) {
    if (typeof input.agent !== 'string' && input.agent !== null) return null
    out.agent = input.agent
  }
  if ('skill_name' in input) {
    if (typeof input.skill_name !== 'string' && input.skill_name !== null) return null
    out.skill_name = input.skill_name
  }
  if ('prompt' in input) {
    if (typeof input.prompt !== 'string' && input.prompt !== null) return null
    out.prompt = input.prompt
  }
  if ('context_fields' in input) {
    const cf = input.context_fields
    if (!Array.isArray(cf) || !cf.every((f) => typeof f === 'string')) return null
    out.context_fields = cf
  }
  if ('post_output_as_comment' in input) {
    if (typeof input.post_output_as_comment !== 'boolean') return null
    out.post_output_as_comment = input.post_output_as_comment
  }
  if ('allow_home_repo' in input) {
    if (typeof input.allow_home_repo !== 'boolean') return null
    out.allow_home_repo = input.allow_home_repo
  }
  if ('continue_branch' in input) {
    if (typeof input.continue_branch !== 'boolean') return null
    out.continue_branch = input.continue_branch
  }
  if ('enabled' in input) {
    if (typeof input.enabled !== 'boolean') return null
    out.enabled = input.enabled
  }
  return out as CardPatch
}

// One element of `actions`: with an id it changes that action, without one it
// creates an action and needs its type.
function parseActionEdit(v: unknown): ActionEdit | null {
  if (!isRecord(v)) return null
  const fields = parseFields(v)
  if (!fields) return null
  if (!('id' in v)) {
    if (fields.action_type === undefined) return null
    return { kind: 'create', fields: fields as CardFields }
  }
  const id = v.id
  if (!isName(id)) return null
  const keys = Object.keys(fields)
  if (keys.length === 1 && keys[0] === 'enabled') return { kind: fields.enabled ? 'enable' : 'disable', id }
  return { kind: 'update', id, patch: fields }
}

/**
 * The save_transition_actions call an approval asks for, or null when the tool
 * is another one or its input is not of the tool's shape (the card then shows
 * the summary line).
 */
export function parseTransitionActionsSave(tool: string, input: unknown): TransitionActionsSave | null {
  if (bareToolName(tool) !== SAVE_TRANSITION_ACTIONS || !isRecord(input)) return null
  const { workflow, transition } = input
  if (!isName(workflow) || !isName(transition)) return null

  const actions: ActionEdit[] = []
  if ('actions' in input) {
    if (!Array.isArray(input.actions)) return null
    for (const raw of input.actions) {
      const edit = parseActionEdit(raw)
      if (!edit) return null
      actions.push(edit)
    }
  }

  let order: string[] | undefined
  if ('order' in input) {
    const o = input.order
    if (!Array.isArray(o) || o.length === 0 || !o.every(isName)) return null
    order = o as string[]
  }

  if (actions.length === 0 && !order) return null
  return { workflow, transition, actions, ...(order && { order }) }
}

export type SettingField =
  | 'action_type'
  | 'agent'
  | 'skill_name'
  | 'session_policy'
  | 'context_fields'
  | 'enabled'
  | 'post_output_as_comment'
  | 'allow_home_repo'
  | 'continue_branch'

const SETTING_FIELDS: SettingField[] = [
  'action_type',
  'agent',
  'skill_name',
  'session_policy',
  'context_fields',
  'enabled',
  'post_output_as_comment',
  'allow_home_repo',
  'continue_branch',
]

/** The non-prompt fields a change sets, in the card's order, with their new value. */
export function patchSettings(patch: CardPatch): { field: SettingField; value: unknown }[] {
  return SETTING_FIELDS.filter((f) => f in patch).map((field) => ({ field, value: patch[field] }))
}

export type PromptChange = { kind: 'none' } | { kind: 'cleared' } | { kind: 'set'; text: string }

/** What a change does to the prompt: leaves it, clears it (null or empty), or sets it. */
export function promptChange(patch: CardPatch): PromptChange {
  if (!('prompt' in patch) || patch.prompt === undefined) return { kind: 'none' }
  if (patch.prompt === null || patch.prompt === '') return { kind: 'cleared' }
  return { kind: 'set', text: patch.prompt }
}

const LONG_PROMPT_LINES = 12

export function isLongPrompt(text: string): boolean {
  return text.split('\n').length > LONG_PROMPT_LINES
}
