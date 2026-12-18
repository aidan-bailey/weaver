/**
 * Client-side copy of the transition action rules the server enforces in
 * api/internal/service/transition_action.go and prompt_template.go, so the admin UI can flag a bad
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

export const ACTION_TYPES: readonly TransitionActionType[] = ['start_session', 'prompt_session', 'end_session', 'run_agent']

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
  'complexity',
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
  run_agent: ['item_chat'],
}

const DEFAULT_POLICY: Readonly<Record<TransitionActionType, SessionPolicy>> = {
  start_session: 'reuse_or_new',
  prompt_session: 'reuse_or_new',
  end_session: 'end',
  run_agent: 'item_chat',
}

export function defaultPolicy(type: TransitionActionType): SessionPolicy {
  return DEFAULT_POLICY[type]
}

/** The default policy of a type the app may not know, or undefined; an own-property check keeps a name like `constructor` from reaching the prototype. */
export function defaultPolicyOf(type: string): SessionPolicy | undefined {
  return Object.hasOwn(DEFAULT_POLICY, type) ? DEFAULT_POLICY[type as TransitionActionType] : undefined
}

/** Keeps the current policy when the new type allows it, else falls back to the default. */
export function policyAfterTypeChange(type: TransitionActionType, current: SessionPolicy): SessionPolicy {
  return POLICIES_BY_TYPE[type].includes(current) ? current : defaultPolicy(type)
}

/** A run_agent prompt is optional (it needs a skill or a prompt, see runContentError), as end_session's is a final message. */
export function promptRequired(type: TransitionActionType): boolean {
  return type !== 'end_session' && type !== 'run_agent'
}

/** Mirrors assistantSkillNamePattern on the server: a shared skill's name, without the leading slash. */
export const SKILL_NAME_PATTERN = /^[a-z0-9][a-z0-9-]{0,63}$/

/** False for the run type, which runs in the mover's assistant chat and uses no agent session. */
export function usesSession(type: TransitionActionType): boolean {
  return type !== 'run_agent'
}

/**
 * True for run_agent and its deprecated alias run_assistant_skill, which run in the mover's
 * assistant chat: they take no session policy, context fields or post-output setting. Takes a
 * string because an approval card holds the type the model sent, which may be neither.
 */
export function runsAgentChat(type: string): boolean {
  return type === 'run_agent' || type === 'run_assistant_skill'
}

/** True for the types that take a shared skill: run_agent runs it, start_session appends its text to the prompt. */
export function actionTakesSkill(type: TransitionActionType): boolean {
  return type === 'run_agent' || type === 'start_session'
}

/** The i18n key of what is wrong with a skill name on a type that takes one, or null; a blank name is allowed (a prompt can stand alone). */
export function skillNameError(type: TransitionActionType, name: string): string | null {
  if (!actionTakesSkill(type) || name.trim() === '') return null
  return SKILL_NAME_PATTERN.test(name) ? null : 'admin.workflowActions.skillNameInvalid'
}

/** The i18n key of a run_agent action's missing agent, or null; mirrors the server's transition_action_agent_required. */
export function agentError(type: TransitionActionType, agent: string): string | null {
  if (type !== 'run_agent') return null
  return agent.trim() === '' ? 'errors.transition_action_agent_required' : null
}

/**
 * The `agent` a save request carries, or undefined to leave it out. The server keeps an omitted
 * agent and resolves a sent one by key again, so an update whose type and agent of that type are
 * both unchanged leaves the agent out. Every other save sends what agentBody does: a create the
 * type's own agent, an update the changed one, and a type change null or '', which clears an agent
 * the new type does not take.
 */
export function agentPayload(
  stored: { action_type: TransitionActionType; agent: string | null } | null,
  type: TransitionActionType,
  agents: ActionAgents,
): string | null | undefined {
  if (stored && stored.action_type === type && (stored.agent ?? '') === agentOfType(type, agents)) return undefined
  return agentBody(type, agents, stored ? { previous: stored.agent } : null)
}

/** The agent a new run_agent action starts with: the first one the options list (the Assistant sorts first), or '' when none is listed or the options are not loaded. */
export function defaultAgentKey(agents: readonly { key: string }[] | undefined): string {
  return agents?.[0]?.key ?? ''
}

/** The agent the form acts on: the one chosen (or stored), else the default; '' leaves a run_agent save blocked. */
export function selectedAgent(chosen: string, agents: readonly { key: string }[] | undefined): string {
  return chosen !== '' ? chosen : defaultAgentKey(agents)
}

/** Whether the type may name an agent: run_agent must (a chat agent), start_session may (a session agent). */
export function actionTakesAgent(type: TransitionActionType): 'required' | 'optional' | 'none' {
  if (type === 'run_agent') return 'required'
  return type === 'start_session' ? 'optional' : 'none'
}

/** The agent a save sends: the form's for run_agent, the form's or null for start_session, null otherwise. */
export function agentToSend(type: TransitionActionType, agent: string): string | null {
  switch (actionTakesAgent(type)) {
    case 'required':
      return agent
    case 'optional':
      return agent === '' ? null : agent
    default:
      return null
  }
}

/**
 * The agent an update sends. A null agent leaves the stored one as it is, and the server clears a
 * start_session action's agent only on an empty string, so a start that had an agent (`previous`)
 * and now has none sends ''. Every other case sends what agentToSend does.
 */
export function agentPatch(type: TransitionActionType, previous: string | null, agent: string): string | null {
  const next = agentToSend(type, agent)
  return next === null && type === 'start_session' && previous !== null ? '' : next
}

/** The choices of a start_session action's agent select: the no-agent choice, the session agents, then the action's own agent when the list lacks it (deleted since). */
export function startAgentOptions(
  sessionAgents: readonly { key: string; name: string }[],
  current: string,
  noAgentLabel: string,
): { key: string; name: string }[] {
  const options = [{ key: '', name: noAgentLabel }, ...sessionAgents.map((a) => ({ key: a.key, name: a.name }))]
  if (current !== '' && !sessionAgents.some((a) => a.key === current)) options.push({ key: current, name: current })
  return options
}

/**
 * The two agents a form holds: a run_agent action's (a chat agent) and a start_session action's (a
 * session agent). The lists share no agent, so each type reads and sends only its own, and a type
 * change moves between them without losing either.
 */
export interface ActionAgents {
  runAgent: string
  startAgent: string
}

/**
 * The form's agents for an action of `type` that stored `stored` (null for none, or for a new
 * action): the stored one lands in its type's field, and the other holds none (''). A run_agent
 * form with none shows the first agent the options list in its place (selectedAgent); a
 * start_session's agent is optional, and a session agent, which the Assistant is not.
 */
export function actionAgentsFor(type: TransitionActionType, stored: string | null): ActionAgents {
  return {
    runAgent: type === 'run_agent' ? (stored ?? '') : '',
    startAgent: type === 'start_session' ? (stored ?? '') : '',
  }
}

/** The form's agent for the type: the run agent for run_agent, the start agent for start_session, '' for a type that takes none. */
export function agentOfType(type: TransitionActionType, agents: ActionAgents): string {
  switch (actionTakesAgent(type)) {
    case 'required':
      return agents.runAgent
    case 'optional':
      return agents.startAgent
    default:
      return ''
  }
}

/** The `agent` of a save's body: agentPatch when editing an action that stored `previous`, agentToSend when creating (`edit` null). */
export function agentBody(
  type: TransitionActionType,
  agents: ActionAgents,
  edit: { previous: string | null } | null,
): string | null {
  const agent = agentOfType(type, agents)
  return edit ? agentPatch(type, edit.previous, agent) : agentToSend(type, agent)
}

/** The i18n key for a run_agent action with neither a skill nor a prompt, or null; mirrors the server's transition_action_run_needs_skill_or_prompt. */
export function runContentError(type: TransitionActionType, skill: string, prompt: string): string | null {
  if (type !== 'run_agent') return null
  return skill.trim() === '' && prompt.trim() === '' ? 'errors.transition_action_run_needs_skill_or_prompt' : null
}

/**
 * Whether a request may carry `allow_home_repo: true`: only a start_session action takes the switch,
 * and the server refuses it on any other type, so a type change away from start_session sends false.
 */
export function actionAllowsHomeRepo(actionType: string, checked: boolean): boolean {
  return actionType === 'start_session' && checked
}

/**
 * Whether a request may carry `continue_branch: true`: only a start_session action takes the switch,
 * and the server refuses it on any other type, so a type change away from start_session sends false.
 */
export function actionContinuesBranch(actionType: string, checked: boolean): boolean {
  return actionType === 'start_session' && checked
}

/** Length in code points, which is how the server counts a prompt's runes. */
export function promptLength(prompt: string): number {
  return Array.from(prompt).length
}

export type PromptProblem = { kind: 'malformed' } | { kind: 'unknown'; name: string }

export type PromptError = { kind: 'required' } | { kind: 'too_long' } | PromptProblem

export type PromptToken = { kind: 'text'; value: string } | { kind: 'placeholder'; name: string }

/** The whitespace trimmed from a placeholder name: ASCII only, as the server's promptNameSpace (trim() also strips U+FEFF). */
const NAME_SPACE_RE = /^[ \t\n\r\f\v]+|[ \t\n\r\f\v]+$/g

/**
 * Mirrors tokenizePromptTemplate on the server: `{{ name }}` is a placeholder (ASCII whitespace trimmed; no brace in the name),
 * `\{{` and `\}}` are a literal `{{` and `}}`, and any other brace or backslash is text.
 * Returns null when a `{{` or `}}` is unpaired.
 */
export function tokenizePrompt(prompt: string): PromptToken[] | null {
  const tokens: PromptToken[] = []
  let text = ''
  let i = 0
  while (i < prompt.length) {
    if (prompt.startsWith('\\{{', i)) {
      text += '{{'
      i += 3
    } else if (prompt.startsWith('\\}}', i)) {
      text += '}}'
      i += 3
    } else if (prompt.startsWith('{{', i)) {
      const end = prompt.indexOf('}}', i + 2)
      if (end < 0 || /[{}]/.test(prompt.slice(i + 2, end))) return null
      if (text !== '') tokens.push({ kind: 'text', value: text })
      text = ''
      tokens.push({ kind: 'placeholder', name: prompt.slice(i + 2, end).replace(NAME_SPACE_RE, '') })
      i = end + 2
    } else if (prompt.startsWith('}}', i)) {
      return null
    } else {
      text += prompt[i]
      i++
    }
  }
  if (text !== '') tokens.push({ kind: 'text', value: text })
  return tokens
}

/** Mirrors validatePromptTemplate on the server: the prompt must tokenize, and every placeholder must be known. */
export function validatePrompt(prompt: string): PromptProblem | null {
  const tokens = tokenizePrompt(prompt)
  if (tokens === null) return { kind: 'malformed' }
  for (const token of tokens) {
    if (token.kind === 'placeholder' && !PLACEHOLDERS.includes(token.name)) return { kind: 'unknown', name: token.name }
  }
  return null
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

/** The known placeholder names a prompt uses, once each, in first-use order; none when the prompt is malformed. */
export function placeholdersUsed(prompt: string): string[] {
  const used: string[] = []
  for (const token of tokenizePrompt(prompt) ?? []) {
    if (token.kind === 'placeholder' && PLACEHOLDERS.includes(token.name) && !used.includes(token.name)) used.push(token.name)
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
