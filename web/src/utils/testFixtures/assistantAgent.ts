import { ASSISTANT_AGENT_KEY, type AssistantAgentRef } from '@/api/assistantTypes'

// Test-only: imported by `*.test.ts` files and never by the app, so it stays out of the bundle. The
// built-in Assistant's agent ref as a chat carries it, for the tests that build chats.
export const ASSISTANT_AGENT: Readonly<Required<AssistantAgentRef>> = Object.freeze({ key: ASSISTANT_AGENT_KEY, name: 'Assistant', icon: 'sparkles' })
