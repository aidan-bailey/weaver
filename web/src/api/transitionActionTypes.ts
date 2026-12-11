export type TransitionActionType = 'start_session' | 'prompt_session' | 'end_session'

export type SessionPolicy = 'new' | 'reuse' | 'reuse_or_new' | 'end'

export type ContextField = 'title' | 'description' | 'comments' | 'repositories' | 'relations' | 'labels' | 'sub_items'

export interface TransitionAction {
  id: string
  transition_id: string
  action_type: TransitionActionType
  prompt: string | null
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
  context_fields?: ContextField[]
  session_policy?: SessionPolicy
  post_output_as_comment?: boolean
  allow_home_repo?: boolean
  enabled?: boolean
}

export type TransitionActionPatch = Partial<TransitionActionInput>
