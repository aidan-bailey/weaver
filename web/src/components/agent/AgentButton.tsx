import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Bot } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Tooltip } from '@/components/ui/Tooltip'
import { useAgentSession, useLoomSettings } from '@/hooks/useAgentSession'
import { isLive } from '@/utils/agentSession'
import { AgentStatusBadge } from './AgentStatusBadge'
import { StartAgentModal } from './StartAgentModal'

interface AgentButtonProps {
  projectKey: string
  itemNumber: number
  displayId: string
  /** The item's namespace when it isn't the active one. */
  namespace?: string
  /** The user may start a session (project owner, admin or member). */
  canStart: boolean
  /** The user is the item's assignee, which starting a session also needs. */
  isAssignee: boolean
  /**
   * Shows the "assign this item to yourself" text when the user isn't the assignee (default true);
   * a caller that offers its own Assign to me, or draws `AgentAssignHint` on a line of its own, turns it off.
   */
  assignHint?: boolean
  /** Opens the item's agent in the Agents dock. */
  onOpen: () => void
  /**
   * Called by Start agent in place of opening the start dialog here, which the caller then owns (a
   * card that can go away while the dialog is open). Without it the button renders the dialog itself.
   */
  onStart?: () => void
}

type AgentAssignHintProps = Pick<AgentButtonProps, 'projectKey' | 'itemNumber' | 'namespace' | 'canStart' | 'isAssignee'> & { className?: string }

/**
 * The "assign this item to yourself" text alone, shown exactly when `AgentButton` would show it. For a
 * row too narrow to hold the sentence beside its buttons (the work item page's top row on a phone).
 */
export function AgentAssignHint({ projectKey, itemNumber, namespace, canStart, isAssignee, className = '' }: AgentAssignHintProps): ReactElement | null {
  const { t } = useTranslation()
  const { enabled } = useLoomSettings()
  const { data: view } = useAgentSession(projectKey, itemNumber, { enabled, tabOpen: false, namespace })
  if (!enabled || !canStart || isAssignee) return null
  if (view?.session && isLive(view.session)) return null
  return <p className={`text-xs text-gray-500 dark:text-gray-400 ${className}`}>{t('agent.assignToStart')}</p>
}

/** The header's agent control: Start agent, or a live session's status badge. */
export function AgentButton({ projectKey, itemNumber, displayId, namespace, canStart, isAssignee, assignHint = true, onOpen, onStart }: AgentButtonProps): ReactElement | null {
  const { t } = useTranslation()
  const { enabled } = useLoomSettings()
  const { data: view } = useAgentSession(projectKey, itemNumber, { enabled, tabOpen: false, namespace })
  const [starting, setStarting] = useState(false)
  if (!enabled) return null
  const session = view?.session
  if (session && isLive(session)) {
    return (
      <Tooltip content={t('agent.statusTooltip')}>
        <button type="button" onClick={onOpen} className="inline-flex items-center">
          <AgentStatusBadge session={session} />
        </button>
      </Tooltip>
    )
  }
  if (!canStart) return null
  if (!isAssignee) return assignHint ? <span className="text-xs text-gray-500 dark:text-gray-400">{t('agent.assignToStart')}</span> : null
  return (
    <>
      <Button size="sm" variant="secondary" onClick={onStart ?? (() => setStarting(true))}>
        <Bot className="mr-1 h-4 w-4" />
        {t('agent.start')}
      </Button>
      {!onStart && starting && (
        <StartAgentModal
          projectKey={projectKey}
          itemNumber={itemNumber}
          namespace={namespace}
          displayId={displayId}
          onClose={() => setStarting(false)}
          onStarted={() => {
            setStarting(false)
            onOpen()
          }}
        />
      )}
    </>
  )
}
