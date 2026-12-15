import { Link, useNavigate, type LinkProps } from 'react-router-dom'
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

/**
 * A link that asks before it leaves a page with an unsaved draft: a plain left click goes through the page's
 * `useDirtyGuard` guard, while a modified click (a new tab) goes straight to the browser.
 */
export function GuardedLink({ to, guard, onClick, ...rest }: LinkProps & { to: string; guard: (action: () => void) => void }) {
  const navigate = useNavigate()
  return (
    <Link
      to={to}
      onClick={(e) => {
        onClick?.(e)
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
        e.preventDefault()
        guard(() => navigate(to))
      }}
      {...rest}
    />
  )
}
