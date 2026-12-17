import type { AGENT_BADGE_COLOR } from '@/utils/agentSession'

// Class strings shared by the agent session components (loom's theme mapped to Weaver's palette).
export const MUTED = 'text-gray-500 dark:text-gray-400'
export const FAINT = 'text-gray-400 dark:text-gray-500'
export const ERROR_TEXT = 'text-red-600 dark:text-red-400'
export const BORDER = 'border-gray-200 dark:border-gray-700'
export const MONO_BLOCK = 'overflow-x-auto whitespace-pre-wrap rounded-md bg-gray-100 dark:bg-gray-900 p-2 font-mono text-xs'
export const TEXT_INPUT =
  'w-full rounded-md border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-800 px-3 py-2 text-sm text-gray-900 dark:text-gray-100 placeholder:text-gray-400 focus:outline-none focus:ring-2 focus:ring-indigo-500 disabled:opacity-50'
export const ATTENTION =
  'border-yellow-300 bg-yellow-50 text-yellow-800 dark:border-yellow-700 dark:bg-yellow-900/20 dark:text-yellow-300'

/** A Badge colour (components/ui/Badge.tsx) to the dot's background. */
export const AGENT_DOT: Record<(typeof AGENT_BADGE_COLOR)[keyof typeof AGENT_BADGE_COLOR], string> = {
  gray: 'bg-gray-400',
  blue: 'bg-blue-500',
  green: 'bg-green-500',
  yellow: 'bg-yellow-500',
  red: 'bg-red-500',
  indigo: 'bg-indigo-500',
}

/** "Close finished agents" as a heading's text button; the heading's uppercase and tracking are switched off for it. */
export const CLOSE_FINISHED_TEXT_CLASS =
  'text-[11px] font-medium normal-case tracking-normal text-indigo-600 hover:underline focus:outline-none focus:ring-2 focus:ring-indigo-500 rounded dark:text-indigo-400'

/** "Close finished agents" in a table's header, looking like the workspace link beside it (Button's `secondary` variant at size `sm`). */
export const CLOSE_FINISHED_BUTTON_CLASS =
  'inline-flex items-center justify-center gap-1.5 px-2.5 py-1.5 text-xs font-medium rounded-md focus:outline-none focus:ring-2 focus:ring-offset-2 dark:focus:ring-offset-gray-900 bg-white text-gray-700 border border-gray-300 hover:bg-gray-50 focus:ring-indigo-500 dark:bg-gray-800 dark:text-gray-200 dark:border-gray-600 dark:hover:bg-gray-700'
