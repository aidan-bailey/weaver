import type { MeaningColor } from '@/utils/agentStatus'

// Class strings used by the agent session components only; the ones shared with other components are in components/ui/styles.ts.
export const FAINT = 'text-gray-400 dark:text-gray-500'
export const MONO_BLOCK = 'overflow-x-auto whitespace-pre-wrap rounded-md bg-gray-100 dark:bg-gray-900 p-2 font-mono text-xs'

/** A Badge colour (components/ui/Badge.tsx) to the dot's background. */
export const AGENT_DOT: Record<MeaningColor, string> = {
  gray: 'bg-gray-400',
  blue: 'bg-blue-500',
  green: 'bg-green-500',
  yellow: 'bg-yellow-500',
  red: 'bg-red-500',
  indigo: 'bg-indigo-500',
}

/** The Agents tables' item cell: it takes the room the other columns leave, and its text truncates (on a phone, wraps) in that instead of widening the table. */
export const ITEM_CELL = 'w-full max-w-0'
/** An Agents table column that a phone does without: the row opens the workspace, which shows the session's cost and its Close button. */
export const WIDE_CELL = 'hidden md:table-cell'

/** "Close finished agents" as a heading's text button; the heading's uppercase and tracking are switched off for it. */
export const CLOSE_FINISHED_TEXT_CLASS =
  '-my-1 py-1 text-[11px] font-medium normal-case tracking-normal text-indigo-600 hover:underline focus:outline-none focus:ring-2 focus:ring-indigo-500 rounded dark:text-indigo-400'

/** "Close finished agents" in a table's header, looking like the workspace link beside it (Button's `secondary` variant at size `sm`). */
export const CLOSE_FINISHED_BUTTON_CLASS =
  'inline-flex items-center justify-center gap-1.5 px-2.5 py-1.5 text-xs font-medium rounded-md focus:outline-none focus:ring-2 focus:ring-offset-2 dark:focus:ring-offset-gray-900 bg-white text-gray-700 border border-gray-300 hover:bg-gray-50 focus:ring-indigo-500 dark:bg-gray-800 dark:text-gray-200 dark:border-gray-600 dark:hover:bg-gray-700'
