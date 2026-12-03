import type { ReactElement } from 'react'
import { Bot } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { AgentSession } from '@/api/agentSessions'
import { Tooltip } from '@/components/ui/Tooltip'
import { agentBadge, agentIndicatorTooltip, type AgentBadge } from '@/utils/agentSession'

/** Pill colours per state, matching AGENT_BADGE_COLOR's Badge colours at the BlockedBadge size. */
const PILL: Record<AgentBadge, string> = {
  starting: 'bg-gray-100 text-gray-700 dark:bg-gray-700 dark:text-gray-300',
  working: 'bg-blue-100 text-blue-700 dark:bg-blue-900/40 dark:text-blue-300',
  needs_you: 'bg-yellow-100 text-yellow-700 dark:bg-yellow-900/40 dark:text-yellow-300',
  your_turn: 'bg-indigo-100 text-indigo-700 dark:bg-indigo-900/40 dark:text-indigo-300',
  done: 'bg-green-100 text-green-700 dark:bg-green-900/40 dark:text-green-300',
  paused: 'bg-gray-100 text-gray-700 dark:bg-gray-700 dark:text-gray-300',
  ended: 'bg-gray-100 text-gray-500 dark:bg-gray-700 dark:text-gray-400',
  sync_error: 'bg-red-100 text-red-700 dark:bg-red-900/40 dark:text-red-300',
  closing: 'bg-yellow-100 text-yellow-700 dark:bg-yellow-900/40 dark:text-yellow-300',
}

/**
 * A compact agent-status pill for a Board card or List row, with the status, wait reason and last
 * update in its tooltip; nothing when the item has no agent session.
 */
export function AgentIndicator({ session }: { session?: AgentSession }): ReactElement | null {
  const { t, i18n } = useTranslation()
  if (!session) return null
  const badge = agentBadge(session)
  const tooltip = agentIndicatorTooltip(session, t, (iso) => new Date(iso).toLocaleString(i18n.language))
  return (
    <Tooltip content={tooltip} maxWidth={280} className="relative inline-flex shrink-0">
      <span
        data-testid="agent-indicator"
        data-agent-status={badge}
        className={`inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 text-xs font-medium shrink-0 ${PILL[badge]}`}
      >
        <Bot className={`h-3 w-3 ${badge === 'working' ? 'animate-pulse' : ''}`} aria-hidden="true" />
        {t(`agent.status.${badge}`)}
      </span>
    </Tooltip>
  )
}
