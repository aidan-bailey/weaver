import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/Badge'
import { Tooltip } from '@/components/ui/Tooltip'
import type { PullRequestState } from '@/api/pullRequests'
import { formatRelativeTime } from '@/utils/duration'
import { pullStateKey } from '@/utils/pullRequests'

const STATE_COLORS = { open: 'green', merged: 'indigo', closed: 'gray' } as const

export function PullRequestStateBadge({ state }: { state: PullRequestState }) {
  const { t } = useTranslation()
  return <Badge color={STATE_COLORS[state]}>{t(pullStateKey(state))}</Badge>
}

/** A relative time ("2h ago") whose tooltip shows the absolute time in the user's timezone. The API sends UTC. */
export function PullRequestTime({ iso }: { iso: string }) {
  return (
    <Tooltip content={new Date(iso).toLocaleString()} position="bottom">
      <span className="whitespace-nowrap">{formatRelativeTime(iso)}</span>
    </Tooltip>
  )
}
