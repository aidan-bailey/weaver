import { useTranslation } from 'react-i18next'
import { Avatar } from '@/components/ui/Avatar'
import { Badge } from '@/components/ui/Badge'
import { isAgent, type MarkedUser } from '@/utils/userKind'

/** A user's name, with the "Agent" tag beside it for an agent. In a narrow row the tag wraps under the name. */
export function UserName({ name, user }: { name: React.ReactNode; user?: MarkedUser | null }) {
  const { t } = useTranslation()
  if (!isAgent(user)) return <>{name}</>
  return (
    <span className="inline-flex max-w-full flex-wrap items-center gap-x-1 align-bottom">
      <span className="min-w-0 truncate">{name}</span>
      <span className="inline-flex shrink-0">
        <Badge color="indigo" data-testid="agent-tag">{t('users.agentTag')}</Badge>
      </span>
    </span>
  )
}

interface AgentAvatarProps {
  name: string
  user?: MarkedUser | null
  fallback?: React.ReactNode
  /** Spacing, where the row has no gap of its own. */
  className?: string
}

/**
 * For a row that names a user without an avatar: the agent's icon in a circle, and `fallback` (the
 * row's own generic icon, if it has one) for anyone else.
 */
export function AgentAvatar({ name, user, fallback = null, className = '' }: AgentAvatarProps) {
  if (!isAgent(user)) return <>{fallback}</>
  return (
    <span className={`inline-flex shrink-0 align-middle ${className}`}>
      <Avatar name={name} agentIcon={user?.agent_icon} size="xs" />
    </span>
  )
}
