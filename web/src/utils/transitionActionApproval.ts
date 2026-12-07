// What an approval card for a transition action write tool shows: the tool's
// input parsed into a change, and the parts of an update that differ from the
// current action. Pure: it imports only types, so a unit test can load it
// without the API client. Prompt text is never altered or escaped here; the
// card renders it as plain preformatted text.
import type {
  TransitionAction,
  TransitionActionInput,
  TransitionActionPatch,
} from '@/api/transitionActionTypes'

export const TRANSITION_ACTION_TOOLS: readonly string[] = [
  'create_transition_action',
  'update_transition_action',
  'delete_transition_action',
  'reorder_transition_actions',
]

export type ActionRef = { workflowId: string; transitionId: string }

export type TransitionActionChange =
  | (ActionRef & { kind: 'create'; fields: TransitionActionInput })
  | (ActionRef & { kind: 'update'; actionId: string; patch: TransitionActionPatch })
  | (ActionRef & { kind: 'disable' | 'enable' | 'delete'; actionId: string })
  | (ActionRef & { kind: 'reorder'; actionIds: string[] })

const ACTION_TYPES = ['start_session', 'prompt_session', 'end_session']
const SESSION_POLICIES = ['new', 'reuse', 'reuse_or_new', 'end']
const CONTEXT_FIELDS = ['title', 'description', 'comments', 'repositories', 'relations', 'labels', 'sub_items']

function isRecord(v: unknown): v is Record<string, unknown> {
  return typeof v === 'object' && v !== null && !Array.isArray(v)
}

function isOneOf(v: unknown, allowed: string[]): boolean {
  return typeof v === 'string' && allowed.includes(v)
}

// The settable fields of an action, read from a tool input. Only keys the
// input holds appear in the result. A field of the wrong type makes the whole
// result null, never a partial one.
function parseFields(input: Record<string, unknown>): TransitionActionPatch | null {
  const out: Record<string, unknown> = {}
  if ('action_type' in input) {
    if (!isOneOf(input.action_type, ACTION_TYPES)) return null
    out.action_type = input.action_type
  }
  if ('session_policy' in input) {
    if (!isOneOf(input.session_policy, SESSION_POLICIES)) return null
    out.session_policy = input.session_policy
  }
  if ('prompt' in input) {
    if (typeof input.prompt !== 'string' && input.prompt !== null) return null
    out.prompt = input.prompt
  }
  if ('context_fields' in input) {
    const cf = input.context_fields
    if (!Array.isArray(cf) || !cf.every((f) => isOneOf(f, CONTEXT_FIELDS))) return null
    out.context_fields = cf
  }
  if ('post_output_as_comment' in input) {
    if (typeof input.post_output_as_comment !== 'boolean') return null
    out.post_output_as_comment = input.post_output_as_comment
  }
  if ('enabled' in input) {
    if (typeof input.enabled !== 'boolean') return null
    out.enabled = input.enabled
  }
  return out as TransitionActionPatch
}

function nonEmptyString(v: unknown): v is string {
  return typeof v === 'string' && v !== ''
}

export function parseTransitionActionChange(tool: string, input: unknown): TransitionActionChange | null {
  if (!TRANSITION_ACTION_TOOLS.includes(tool) || !isRecord(input)) return null
  const { workflow_id: workflowId, transition_id: transitionId } = input
  if (!nonEmptyString(workflowId) || !nonEmptyString(transitionId)) return null
  const ref: ActionRef = { workflowId, transitionId }

  if (tool === 'create_transition_action') {
    const fields = parseFields(input)
    if (!fields || fields.action_type === undefined) return null
    return { ...ref, kind: 'create', fields: fields as TransitionActionInput }
  }

  if (tool === 'reorder_transition_actions') {
    const ids = input.action_ids
    if (!Array.isArray(ids) || !ids.every((id) => typeof id === 'string')) return null
    return { ...ref, kind: 'reorder', actionIds: ids as string[] }
  }

  const actionId = input.action_id
  if (!nonEmptyString(actionId)) return null

  if (tool === 'delete_transition_action') return { ...ref, kind: 'delete', actionId }

  const patch = parseFields(input)
  if (!patch) return null
  const keys = Object.keys(patch)
  if (keys.length === 1 && keys[0] === 'enabled') {
    return { ...ref, kind: patch.enabled ? 'enable' : 'disable', actionId }
  }
  return { ...ref, kind: 'update', actionId, patch }
}

export type SettingChange = {
  field: 'action_type' | 'session_policy' | 'context_fields' | 'enabled' | 'post_output_as_comment'
  before: unknown
  after: unknown
}

const SETTING_FIELDS: SettingChange['field'][] = [
  'action_type',
  'session_policy',
  'context_fields',
  'enabled',
  'post_output_as_comment',
]

function sameValue(a: unknown, b: unknown): boolean {
  if (Array.isArray(a) && Array.isArray(b)) {
    return a.length === b.length && a.every((v, i) => v === b[i])
  }
  return a === b
}

// The non-prompt fields the patch sets, with their current value, leaving out
// those already at the patched value. With no current action every patched
// field is listed and its before is undefined.
export function settingChanges(current: TransitionAction | undefined, patch: TransitionActionPatch): SettingChange[] {
  const out: SettingChange[] = []
  for (const field of SETTING_FIELDS) {
    if (!(field in patch)) continue
    const before = current?.[field]
    const after = patch[field]
    if (current && sameValue(before, after)) continue
    out.push({ field, before, after })
  }
  return out
}

export type PromptChange =
  | { kind: 'none' }
  | { kind: 'cleared' }
  | { kind: 'diff'; before: string; after: string }
  | { kind: 'set'; text: string }

export function promptChange(current: TransitionAction | undefined, patch: TransitionActionPatch): PromptChange {
  if (!('prompt' in patch)) return { kind: 'none' }
  const next = patch.prompt
  if (next === undefined) return { kind: 'none' }
  if (next === null || next === '') return { kind: 'cleared' }
  if (!current) return { kind: 'set', text: next }
  if (current.prompt === next) return { kind: 'none' }
  if (current.prompt === null || current.prompt === '') return { kind: 'set', text: next }
  return { kind: 'diff', before: current.prompt, after: next }
}

// The first max characters (code points) of a prompt, with an ellipsis when
// cut.
export function promptStart(prompt: string | null | undefined, max = 300): string {
  if (!prompt) return ''
  const chars = Array.from(prompt)
  if (chars.length <= max) return prompt
  return chars.slice(0, max).join('') + '…'
}

const LONG_PROMPT_LINES = 12

export function isLongPrompt(text: string): boolean {
  return text.split('\n').length > LONG_PROMPT_LINES
}
