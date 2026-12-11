// Wire types of the agent environment API. Kept free of `./client` so pure modules (and their tests) can import them.

/** Where a variable collection lives: one of three owners. */
export type AgentEnvScopeRef =
  | { scope: 'namespace'; namespace: string }
  | { scope: 'project'; namespace?: string; projectKey: string }
  | { scope: 'repository'; namespace: string; repositoryId: string }

/** A stored variable. A secret's `value` is never returned. */
export interface AgentEnvVar {
  name: string
  secret: boolean
  value?: string
  created_at: string
  updated_at: string
}

export interface AgentEnvInput {
  name: string
  value: string
  secret: boolean
}

/** The fields of a variable to change; an omitted field is kept. */
export interface AgentEnvPatch {
  name?: string
  value?: string
  secret?: boolean
}

/** A variable a repository could preselect: its namespace's, or one of an assigned project's. */
export interface AgentEnvCandidate {
  name: string
  secret: boolean
  owner: 'namespace' | 'project'
  project_key?: string
  overridden: boolean
}

/** A repository's default names and the candidates they are picked from. */
export interface AgentEnvDefaults {
  names: string[]
  candidates: AgentEnvCandidate[]
}

/** A variable a session start can pick, whichever owner defines it. */
export interface AgentEnvOption {
  name: string
  secret: boolean
  owner: 'namespace' | 'project' | 'repository'
  /** Whether the repository preselects it. */
  default: boolean
}
