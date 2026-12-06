// Wire types of the assistant skills API (api/internal/model/assistant_skill.go
// and api/internal/handler). Kept free of '@/api/client' so pure modules and
// their unit tests can import them.

export type AssistantSkillScope = 'global' | 'namespace' | 'project' | 'user'

export interface AssistantSkill {
  id: string
  scope: AssistantSkillScope
  /** Set for namespace and project skills. */
  namespace?: string
  /** Set for project skills. */
  project_key?: string
  name: string
  description: string
  body: string
  version: number
  created_by: string | null
  created_at: string
  updated_at: string
  updated_by: string | null
  updated_by_name: string | null
}

/** One entry of a skill's history, newest first. `body` comes only with the single-version read. */
export interface AssistantSkillVersion {
  version: number
  name: string
  description: string
  body?: string
  /** The version this one restored, when it came from a restore. */
  restored_from: number | null
  edited_by: string | null
  edited_by_name: string | null
  edited_at: string
}

/** What the picker lists: a skill without its body. */
export interface AssistantSkillSummary {
  id: string
  scope: AssistantSkillScope
  name: string
  description: string
  version: number
}

/** The skills a chat can invoke: shared ones by precedence, and the caller's own. */
export interface AssistantSkillsInEffect {
  shared: AssistantSkillSummary[]
  personal: AssistantSkillSummary[]
}

export interface AssistantSkillInput {
  name: string
  description: string
  body: string
}

/** Where a skill collection lives; selects the list and create endpoint. */
export type SkillScopeRef =
  | { scope: 'global' }
  | { scope: 'namespace'; namespace: string }
  | { scope: 'project'; namespace: string; projectKey: string }
  | { scope: 'user' }
