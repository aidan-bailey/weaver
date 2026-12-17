import type { AGENT_BADGE_COLOR } from '@/utils/agentSession'

// Class strings used by the agent session components only; the ones shared with other components are in components/ui/styles.ts.
export const FAINT = 'text-gray-400 dark:text-gray-500'
export const MONO_BLOCK = 'overflow-x-auto whitespace-pre-wrap rounded-md bg-gray-100 dark:bg-gray-900 p-2 font-mono text-xs'

/** A Badge colour (components/ui/Badge.tsx) to the dot's background. */
export const AGENT_DOT: Record<(typeof AGENT_BADGE_COLOR)[keyof typeof AGENT_BADGE_COLOR], string> = {
  gray: 'bg-gray-400',
  blue: 'bg-blue-500',
  green: 'bg-green-500',
  yellow: 'bg-yellow-500',
  red: 'bg-red-500',
  indigo: 'bg-indigo-500',
}
