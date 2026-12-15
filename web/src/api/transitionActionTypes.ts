export type TransitionActionType = 'start_session' | 'prompt_session' | 'end_session' | 'run_agent'

export type SessionPolicy = 'new' | 'reuse' | 'reuse_or_new' | 'end' | 'item_chat'

export type ContextField = 'title' | 'description' | 'comments' | 'repositories' | 'relations' | 'labels' | 'sub_items'

export interface TransitionAction {
  id: string
  transition_id: string
  action_type: TransitionActionType
  prompt: string | null
  /** The key of the assistant agent a run_agent action runs; kept after the agent is deleted. Null for every other type. */
  agent: string | null
  /** The shared assistant skill a run_agent action runs, or a start_session action appends to its prompt, without a leading slash; null when it has none and for every other type. */
  skill_name: string | null
  context_fields: ContextField[]
  session_policy: SessionPolicy
  post_output_as_comment: boolean
  allow_home_repo: boolean
  /** Whether a start_session action starts on the branch the item's last session pushed; false for every other type. */
  continue_branch: boolean
  enabled: boolean
  position: number
  created_by: string | null
  created_at: string
  updated_at: string
}

export interface TransitionActionInput {
  action_type: TransitionActionType
  prompt?: string | null
  agent?: string | null
  skill_name?: string | null
  context_fields?: ContextField[]
  session_policy?: SessionPolicy
  post_output_as_comment?: boolean
  allow_home_repo?: boolean
  continue_branch?: boolean
  enabled?: boolean
}

export type TransitionActionPatch = Partial<TransitionActionInput>

/** An agent a move may run: one whose unattended rule isn't `off`. */
export interface TransitionActionAgentOption {
  key: string
  name: string
  unattended_rule: string
}

/** What GET /admin/workflows/transition-action-options answers, typing only what the web reads. */
export interface TransitionActionOptions {
  agents: TransitionActionAgentOption[]
}
