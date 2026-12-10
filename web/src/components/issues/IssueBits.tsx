import { useTranslation } from 'react-i18next'
import { Avatar } from '@/components/ui/Avatar'
import { Badge } from '@/components/ui/Badge'
import { Tooltip } from '@/components/ui/Tooltip'
import type { GitHubIssue, IssueLabel, IssueUser } from '@/api/githubIssues'
import { formatRelativeTime } from '@/utils/duration'
import { issueStateKey, labelChipStyle, safeImageSrc } from '@/utils/githubIssues'

const STATE_COLORS = { open: 'green', closed: 'indigo', notPlanned: 'gray' } as const

export function IssueStateBadge({ issue }: { issue: Pick<GitHubIssue, 'state' | 'state_reason'> }) {
  const { t } = useTranslation()
  const key = issueStateKey(issue)
  const color = STATE_COLORS[key.slice('issues.state.'.length) as keyof typeof STATE_COLORS]
  return <Badge color={color}>{t(key)}</Badge>
}

/** A chip per label in its own colour; a label whose colour is not six hex digits gets a gray chip. */
export function IssueLabelChips({ labels }: { labels: IssueLabel[] }) {
  return (
    <>
      {labels.map((label) => {
        const style = labelChipStyle(label.color)
        return (
          <span
            key={label.name}
            style={style ?? undefined}
            className={`inline-flex shrink-0 items-center whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-medium ${
              style ? '' : 'bg-gray-100 text-gray-700 dark:bg-gray-700 dark:text-gray-300'
            }`}
          >
            {label.name}
          </span>
        )
      })}
    </>
  )
}

/** The assignees' avatars; with `withLogins`, each avatar is followed by the login as text. */
export function IssueUsers({ users, withLogins = false }: { users: IssueUser[]; withLogins?: boolean }) {
  if (withLogins) {
    return (
      <span className="inline-flex flex-wrap items-center gap-x-3 gap-y-1">
        {users.map((user) => (
          <span key={user.login} className="inline-flex items-center gap-1.5">
            <Avatar name={user.login} avatarUrl={safeImageSrc(user.avatar_url) ?? undefined} size="xs" />
            {user.login}
          </span>
        ))}
      </span>
    )
  }
  return (
    <span className="inline-flex items-center -space-x-1">
      {users.map((user) => (
        <Avatar key={user.login} name={user.login} avatarUrl={safeImageSrc(user.avatar_url) ?? undefined} size="xs" />
      ))}
    </span>
  )
}

/** A relative time ("2h ago") whose tooltip shows the absolute time in the user's timezone. The API sends UTC. */
export function IssueTime({ iso }: { iso: string }) {
  return (
    <Tooltip content={new Date(iso).toLocaleString()} position="bottom">
      <span className="whitespace-nowrap">{formatRelativeTime(iso)}</span>
    </Tooltip>
  )
}
