export type TransitionActionType = 'start_session' | 'prompt_session' | 'end_session' | 'run_assistant_skill'

export type SessionPolicy = 'new' | 'reuse' | 'reuse_or_new' | 'end' | 'item_chat'

export type ContextField = 'title' | 'description' | 'comments' | 'repositories' | 'relations' | 'labels' | 'sub_items'

export interface TransitionAction {
  id: string
  transition_id: string
  action_type: TransitionActionType
  prompt: string | null
  /** The shared assistant skill a run_assistant_skill action runs, without a leading slash; null for every other type. */
  skill_name: string | null
  context_fields: ContextField[]
  session_policy: SessionPolicy
  post_output_as_comment: boolean
  allow_home_repo: boolean
  enabled: boolean
  position: number
  created_by: string | null
  created_at: string
  updated_at: string
}

export interface TransitionActionInput {
  action_type: TransitionActionType
  prompt?: string | null
  skill_name?: string | null
  context_fields?: ContextField[]
  session_policy?: SessionPolicy
  post_output_as_comment?: boolean
  allow_home_repo?: boolean
  enabled?: boolean
}

export type TransitionActionPatch = Partial<TransitionActionInput>
