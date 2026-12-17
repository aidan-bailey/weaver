import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { AgentSessionUsage } from '@/api/agentSessions'
import { Tooltip } from '@/components/ui/Tooltip'
import { agentCostDetails, agentCostText } from '@/utils/agentCost'

interface AgentCostProps {
  usage: AgentSessionUsage | null
  /** Wraps the cost text (the archives' "Final cost: …"); the hover stays the same. */
  label?: (text: string) => string
}

/** A session's cost: the headline dollars and plan share, with the per-figure breakdown on hover. */
export function AgentCost({ usage, label }: AgentCostProps): ReactElement {
  const { t, i18n } = useTranslation()
  const text = agentCostText(usage, t, i18n.language)
  const cost = <span data-testid="agent-cost" className="cursor-default">{label ? label(text) : text}</span>
  if (!usage) return cost
  const details = agentCostDetails(usage, t, i18n.language, (iso) => new Date(iso).toLocaleString(i18n.language))
  return (
    <Tooltip content={details} maxWidth={420} focusable>
      {cost}
    </Tooltip>
  )
}
