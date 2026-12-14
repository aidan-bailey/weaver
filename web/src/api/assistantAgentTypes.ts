// The admin API's shapes for assistant agents (api/internal/handler/assistant_agent.go).
// Types only, so the pure helpers in web/src/utils/assistantAgents.ts can import them
// without pulling in the API client.

/** An agent as the admin list shows it (handler assistantAgentSummary): never its instructions. */
export interface AssistantAgentSummary {
  key: string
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
}

/** POST /admin/assistant-agents. Model and effort are left out for the default. */
export interface AssistantAgentCreate {
  key: string
  name: string
  description: string
  icon: string
  instructions: string
  tool_set: string
  unattended_rule: string
  model?: string
  effort?: string
}

/** PATCH /admin/assistant-agents/{key}: an omitted field is kept; model or effort '' clears it. */
export type AssistantAgentPatch = Partial<Omit<AssistantAgentCreate, 'key'>>
