// The admin API's shapes for assistant agents (api/internal/handler/assistant_agent.go).
// Types only, so the pure helpers in web/src/utils/assistantAgents.ts can import them
// without pulling in the API client.

export type AssistantAgentPlace = 'chat' | 'session'

/** An agent as the admin list shows it (handler assistantAgentSummary): never its instructions. */
export interface AssistantAgentSummary {
  key: string
  /** Where the agent runs: a Weaver chat, or a loom session. */
  place: AssistantAgentPlace
  /** A session agent's account, or null for the workspace's default. Always null on a chat agent. */
  account: string | null
  /** A session agent's permission mode, or null for the workspace's setting. Always null on a chat agent. */
  permission_mode: string | null
  name: string
  description: string
  icon: string
  builtin: boolean
  tool_set: string
  unattended_rule: string
  /** null: the agent uses the default for agents (the Features card's setting, else the runner's). */
  model: string | null
  effort: string | null
  /** Whether a built-in runs its default instructions from code (no edit stored). */
  instructions_default: boolean
  created_at: string
  updated_at: string
}

/** One agent (GET, PATCH, reset-instructions): the instructions that run, and a built-in's default. */
export interface AssistantAgentDetail extends AssistantAgentSummary {
  instructions: string
  /** A built-in's default instructions; absent on a custom agent. */
  default_instructions?: string
}

/** One tool of a set, as the form shows it; `asks` is whether it asks the user before it runs. */
export interface AssistantToolOption {
  name: string
  kind: string
  asks: boolean
}

/** One tool set an agent can have. */
export interface AssistantToolSetOption {
  name: string
  tools: AssistantToolOption[]
}

/** GET /admin/assistant-agents/options: the choices code offers. */
export interface AssistantAgentOptions {
  tool_sets: AssistantToolSetOption[]
  unattended_rules: string[]
  icons: string[]
  instructions_max_bytes: number
  // The four below are absent from an older API: read them through the helpers in utils/assistantAgents.ts.
  places?: string[]
  /** The tool sets a session agent can have (they are not in tool_sets). */
  session_tool_sets?: string[]
  /** Loom's permission modes. */
  permission_modes?: string[]
  session_instructions_max_bytes?: number
}

/** POST /admin/assistant-agents. Model and effort are left out for the default. */
export interface AssistantAgentCreate {
  /** Absent makes a chat agent. */
  place?: AssistantAgentPlace
  key: string
  name: string
  description: string
  icon: string
  instructions: string
  tool_set: string
  unattended_rule: string
  model?: string
  effort?: string
  /** A session agent's account and permission mode; absent is unset. */
  account?: string
  permission_mode?: string
}

/** PATCH /admin/assistant-agents/{key}: an omitted field is kept; model, effort, account or permission_mode '' clears it. */
export type AssistantAgentPatch = Partial<Omit<AssistantAgentCreate, 'key' | 'place'>>
