import type { ReactElement } from 'react'
import { Bot } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { AgentSession } from '@/api/agentSessions'
import { Tooltip } from '@/components/ui/Tooltip'
import { agentBadge, agentIndicatorTooltip } from '@/utils/agentSession'
import { MEANING_COLOR, sessionMeaning, sessionWord, type MeaningColor } from '@/utils/agentStatus'

/** The pill's classes per colour name, at the BlockedBadge size (MEANING_COLOR names the colour of a meaning). */
const PILL: Record<MeaningColor, string> = {
  gray: 'bg-gray-100 text-gray-700 dark:bg-gray-700 dark:text-gray-300',
  blue: 'bg-blue-100 text-blue-700 dark:bg-blue-900/40 dark:text-blue-300',
  yellow: 'bg-yellow-100 text-yellow-700 dark:bg-yellow-900/40 dark:text-yellow-300',
  indigo: 'bg-indigo-100 text-indigo-700 dark:bg-indigo-900/40 dark:text-indigo-300',
  green: 'bg-green-100 text-green-700 dark:bg-green-900/40 dark:text-green-300',
  red: 'bg-red-100 text-red-700 dark:bg-red-900/40 dark:text-red-300',
}

interface AgentIndicatorProps {
  session?: AgentSession
  /** Below 20rem of the nearest `@container` the pill keeps only its icon; the status word stays for assistive technology. */
  collapsible?: boolean
}

/**
 * A compact agent-status pill for a Board card or List row, with the status, wait reason and last
 * update in its tooltip; nothing when the item has no agent session.
 */
export function AgentIndicator({ session, collapsible = false }: AgentIndicatorProps): ReactElement | null {
  const { t, i18n } = useTranslation()
  if (!session) return null
  const badge = agentBadge(session)
  const meaning = sessionMeaning(session)
  const tooltip = agentIndicatorTooltip(session, t, (iso) => new Date(iso).toLocaleString(i18n.language))
  return (
    <Tooltip content={tooltip} maxWidth={280} className="relative inline-flex shrink-0">
      <span
        data-testid="agent-indicator"
        data-agent-status={badge}
        data-agent-meaning={meaning}
        className={`inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 text-xs font-medium shrink-0 ${PILL[MEANING_COLOR[meaning]]}`}
      >
        <Bot className={`h-3 w-3 ${meaning === 'working' ? 'animate-pulse' : ''}`} aria-hidden="true" />
        <span className={collapsible ? '@max-[20rem]:sr-only' : undefined}>{sessionWord(session, t)}</span>
      </span>
    </Tooltip>
  )
}
