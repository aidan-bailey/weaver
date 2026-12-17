/**
 * Pure helpers of the Assistant agents admin page: the field checks the form
 * runs before it sends, the key it suggests from a name, and the bodies it
 * sends. The server stays the authority: keep these in step with
 * api/internal/service/assistant_agent.go (assistantAgentKeyPattern,
 * reservedAgentKey, agentLine, checkAgentInstructions) and
 * api/internal/assistant/agents.go (UnattendedRules, BuiltinAgents), which
 * nothing compiles across.
 *
 * This module must stay free of `@/api/client` (directly or through imports)
 * so unit tests can import it.
 */
import type {
  AssistantAgentCreate,
  AssistantAgentDetail,
  AssistantAgentOptions,
  AssistantAgentPatch,
  AssistantToolSetOption,
} from '@/api/assistantAgentTypes'
import { utf8Bytes } from './assistantSkills'

export const AGENT_KEY_PATTERN = /^[a-z0-9][a-z0-9-]{0,63}$/
/** Keys no custom agent can take: the built-in agents' and the admin routes' path words. */
export const RESERVED_AGENT_KEYS: readonly string[] = ['assistant', 'new', 'options', 'designer', 'planner']
export const AGENT_KEY_MAX = 64
export const AGENT_NAME_MAX = 40
export const AGENT_DESCRIPTION_MAX = 200
/** The server's limit; the options read's instructions_max_bytes wins when it has loaded. */
export const AGENT_INSTRUCTIONS_MAX_BYTES = 65536
/** The unattended rules this build has words for; a newer server's others show by name. */
export const UNATTENDED_RULES: readonly string[] = ['off', 'read_only', 'standard', 'own_item']

/** Whether the server would take key for a new agent (it also refuses one another agent has). */
export function agentKeyOk(key: string): boolean {
  return AGENT_KEY_PATTERN.test(key) && !RESERVED_AGENT_KEYS.includes(key)
}

/**
 * Whether key is a path the API serves under /admin/assistant-agents/ and that the page's /:agentKey route also
 * matches, so it is no agent: the page must not ask for it as one. Only `options`: `new` has its own route, and the
 * other reserved keys (`designer`, `planner`) are real built-in agents.
 */
export function isServerRouteKey(key: string): boolean {
  return key === 'options'
}

/** A key for a name: its letters and digits, lowercased and unaccented, runs of anything else as one hyphen. */
export function suggestAgentKey(name: string): string {
  return name
    .normalize('NFKD')
    .replace(/\p{M}/gu, '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, AGENT_KEY_MAX)
    .replace(/-+$/, '')
}

/** A name or description as the server takes it: 1 to max characters once trimmed, with no control character. */
export function agentLineOk(s: string, max: number): boolean {
  const trimmed = s.trim()
  const n = [...trimmed].length
  return n >= 1 && n <= max && !/\p{Cc}/u.test(trimmed)
}

/** What the form edits; model and effort '' mean the default for agents. */
export interface AgentDraft {
  key: string
  name: string
  description: string
  icon: string
  instructions: string
  tool_set: string
  unattended_rule: string
  model: string
  effort: string
}

export function draftFromAgent(a: AssistantAgentDetail): AgentDraft {
  return {
    key: a.key,
    name: a.name,
    description: a.description,
    icon: a.icon,
    instructions: a.instructions,
    tool_set: a.tool_set,
    unattended_rule: a.unattended_rule,
    model: a.model ?? '',
    effort: a.effort ?? '',
  }
}

/** The tool set a new agent starts on: the first none of whose tools asks, else the first. */
export function defaultToolSet(o: AssistantAgentOptions): string {
  const quiet = o.tool_sets.find((s) => s.tools.every((t) => !t.asks))
  return (quiet ?? o.tool_sets[0])?.name ?? ''
}

/** A new agent's form: it can't run from a move until the admin says so (spec section 1). */
export function newAgentDraft(o: AssistantAgentOptions): AgentDraft {
  return {
    key: '',
    name: '',
    description: '',
    icon: o.icons[0] ?? '',
    instructions: '',
    tool_set: defaultToolSet(o),
    unattended_rule: 'off',
    model: '',
    effort: '',
  }
}

/** A field's problem as an i18n key: the server's own error text, so both read the same. */
export interface DraftProblem {
  key: string
  params?: Record<string, number>
}

export type DraftField = 'key' | 'name' | 'description' | 'instructions'

/** The fields the server would refuse. The key is checked only when creating: it never changes after. */
export function draftProblems(
  d: AgentDraft,
  o: { creating: boolean; maxBytes: number },
): Partial<Record<DraftField, DraftProblem>> {
  const out: Partial<Record<DraftField, DraftProblem>> = {}
  if (o.creating && !agentKeyOk(d.key)) out.key = { key: 'errors.assistant_agent_key_invalid' }
  if (!agentLineOk(d.name, AGENT_NAME_MAX)) {
    out.name = { key: 'errors.assistant_agent_name_invalid', params: { max: AGENT_NAME_MAX } }
  }
  if (!agentLineOk(d.description, AGENT_DESCRIPTION_MAX)) {
    out.description = { key: 'errors.assistant_agent_description_invalid', params: { max: AGENT_DESCRIPTION_MAX } }
  }
  if (utf8Bytes(d.instructions) > o.maxBytes) {
    out.instructions = { key: 'errors.assistant_agent_instructions_too_large', params: { max: o.maxBytes } }
  }
  return out
}

const DRAFT_FIELDS: readonly (keyof AgentDraft)[] = [
  'key',
  'name',
  'description',
  'icon',
  'instructions',
  'tool_set',
  'unattended_rule',
  'model',
  'effort',
]

/** The fields a save sends trimmed (see agentPatch): whitespace around them alone is no change. */
const TRIMMED_FIELDS: ReadonlySet<keyof AgentDraft> = new Set<keyof AgentDraft>(['name', 'description', 'model'])

/** Whether a save of `a` over `b` would send nothing: name, description and model are compared trimmed. */
export function draftsEqual(a: AgentDraft, b: AgentDraft): boolean {
  return DRAFT_FIELDS.every((f) => (TRIMMED_FIELDS.has(f) ? a[f].trim() === b[f].trim() : a[f] === b[f]))
}

/**
 * The Effort select's levels: the ones this build knows, then the agent's own when it is not among them (a newer
 * server and a stale tab), so the select shows it and not the default.
 */
export function effortOptions(known: readonly string[], value: string): readonly string[] {
  return value && !known.includes(value) ? [...known, value] : known
}

/** The create body: lines and model trimmed, an unset model or effort left out. */
export function agentCreateBody(d: AgentDraft): AssistantAgentCreate {
  const body: AssistantAgentCreate = {
    key: d.key,
    name: d.name.trim(),
    description: d.description.trim(),
    icon: d.icon,
    instructions: d.instructions,
    tool_set: d.tool_set,
    unattended_rule: d.unattended_rule,
  }
  const model = d.model.trim()
  if (model) body.model = model
  if (d.effort) body.effort = d.effort
  return body
}

/**
 * The PATCH body: only what differs from base. A built-in's tool set and rule
 * come from code, so they are never sent for one; a model or effort cleared to
 * '' is sent as '', which the API reads as "back to the default".
 */
export function agentPatch(base: AgentDraft, d: AgentDraft, builtin: boolean): AssistantAgentPatch {
  const patch: AssistantAgentPatch = {}
  const name = d.name.trim()
  if (name !== base.name.trim()) patch.name = name
  const description = d.description.trim()
  if (description !== base.description.trim()) patch.description = description
  if (d.icon !== base.icon) patch.icon = d.icon
  if (d.instructions !== base.instructions) patch.instructions = d.instructions
  if (!builtin) {
    if (d.tool_set !== base.tool_set) patch.tool_set = d.tool_set
    if (d.unattended_rule !== base.unattended_rule) patch.unattended_rule = d.unattended_rule
  }
  const model = d.model.trim()
  if (model !== base.model.trim()) patch.model = model
  if (d.effort !== base.effort) patch.effort = d.effort
  return patch
}

/** A set's tools that run without asking and those that ask, each in the options' order. */
export function toolSetSplit(set: AssistantToolSetOption): { noAsk: string[]; asks: string[] } {
  return {
    noAsk: set.tools.filter((t) => !t.asks).map((t) => t.name),
    asks: set.tools.filter((t) => t.asks).map((t) => t.name),
  }
}

/** The i18n keys of a rule's label and description, or null for a rule this build has no words for. */
export function ruleLabelKeys(rule: string): { label: string; description: string } | null {
  if (!UNATTENDED_RULES.includes(rule)) return null
  return { label: `assistantAgents.rule.${rule}.label`, description: `assistantAgents.rule.${rule}.description` }
}
