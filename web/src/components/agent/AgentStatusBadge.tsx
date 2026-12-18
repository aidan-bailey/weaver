import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { AgentSession } from '@/api/agentSessions'
import { Badge } from '@/components/ui/Badge'
import { MEANING_COLOR, sessionMeaning, sessionWord } from '@/utils/agentStatus'

export function AgentStatusBadge({ session, testId }: { session: AgentSession; testId?: string }): ReactElement {
  const { t } = useTranslation()
  const meaning = sessionMeaning(session)
  return (
    <Badge color={MEANING_COLOR[meaning]} data-testid={testId ?? 'agent-status-badge'} data-agent-meaning={meaning}>
      {sessionWord(session, t)}
    </Badge>
  )
}
