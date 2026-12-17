import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { AgentSession } from '@/api/agentSessions'
import { Badge } from '@/components/ui/Badge'
import { AGENT_BADGE_COLOR, agentBadge } from '@/utils/agentSession'

export function AgentStatusBadge({ session, testId }: { session: AgentSession; testId?: string }): ReactElement {
  const { t } = useTranslation()
  const badge = agentBadge(session)
  return <Badge color={AGENT_BADGE_COLOR[badge]} testId={testId}>{t(`agent.status.${badge}`)}</Badge>
}
