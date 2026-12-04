import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { ExternalLink } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { useAgentArchives, useAgentSession, useLoomSettings } from '@/hooks/useAgentSession'
import { isCloseFailed, isClosing, isLive, loomSessionUrl } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import { AgentArchives } from './AgentArchives'
import { AgentClosing } from './AgentClosing'
import { AgentConversation } from './AgentConversation'
import { AgentStatusBadge } from './AgentStatusBadge'
import { CloseAgentModal } from './CloseAgentModal'
import { StartAgentModal } from './StartAgentModal'
import { ATTENTION, ERROR_TEXT, MUTED } from './styles'

interface AgentTabProps {
  projectKey: string
  itemNumber: number
  displayId: string
  /** The user may manage sessions (project owner, admin or member). */
  canStart: boolean
  /** The user is the item's assignee, which starting a session also needs. */
  isAssignee: boolean
}

/** The work item's Agent tab: the session's state, conversation, asks and reply box. */
export function AgentTab({ projectKey, itemNumber, displayId, canStart, isAssignee }: AgentTabProps): ReactElement {
  const { t } = useTranslation()
  const { enabled, webUrl } = useLoomSettings()
  const { data: view, isLoading, error } = useAgentSession(projectKey, itemNumber, { enabled, tabOpen: true })
  const [starting, setStarting] = useState(false)
  const [closing, setClosing] = useState(false)
  const { data: archives } = useAgentArchives(projectKey, itemNumber, enabled, view?.session.ended_at)

  const startModal = starting && (
    <StartAgentModal
      projectKey={projectKey}
      itemNumber={itemNumber}
      displayId={displayId}
      onClose={() => setStarting(false)}
      onStarted={() => setStarting(false)}
    />
  )

  const startControl = (label: string) =>
    canStart &&
    (isAssignee ? (
      <Button onClick={() => setStarting(true)}>{label}</Button>
    ) : (
      <p className={`text-xs ${MUTED}`}>{t('agent.assignToStart')}</p>
    ))

  if (isLoading) return <Spinner />
  if (error) return <p className={`text-sm ${ERROR_TEXT}`}>{getLocalizedError(error, t, 'agent.loadFailed')}</p>

  if (!view) {
    return (
      <div className="space-y-3 py-6 text-center">
        <p className={`text-sm ${MUTED}`}>{t('agent.empty')}</p>
        {startControl(t('agent.start'))}
        {startModal}
      </div>
    )
  }

  const { session, loom } = view
  const live = isLive(session)
  const closingNow = isClosing(session)
  const archiveList = archives && archives.length > 0 && (
    <AgentArchives projectKey={projectKey} itemNumber={itemNumber} archives={archives} />
  )
  const link = loomSessionUrl(webUrl, session.loom_session_id)
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <AgentStatusBadge session={session} />
        <span className="text-sm font-medium text-gray-900 dark:text-gray-100">{session.title}</span>
        {loom?.branch && <span className={`font-mono text-xs ${MUTED}`}>{t('agent.branch', { branch: loom.branch })}</span>}
        {live && !closingNow && !isCloseFailed(session) && canStart && (
          <Button variant="secondary" size="sm" onClick={() => setClosing(true)}>{t('agent.close.button')}</Button>
        )}
        {link && (
          <a href={link} target="_blank" rel="noopener noreferrer" className="ml-auto inline-flex items-center gap-1 text-sm text-indigo-600 dark:text-indigo-400 hover:underline">
            {t('agent.openInLoom')}
            <ExternalLink className="h-3.5 w-3.5" />
          </a>
        )}
      </div>
      {live && view.loom_error && (
        <p className={`rounded-md border p-2 text-sm ${ATTENTION}`}>
          {t('agent.loomError', { reason: t(`errors.${view.loom_error}`) })}
        </p>
      )}
      {live && (
        <AgentClosing projectKey={projectKey} itemNumber={itemNumber} session={session} loom={loom} canManage={canStart} />
      )}
      {!live ? (
        <div className="space-y-3">
          {session.close_step === 'failed' && session.close_error && (
            // A close_error's key may carry a {{message}} placeholder (loom_rejected) it has no value for.
            <p className={`text-sm ${ERROR_TEXT}`}>
              {t('agent.close.failed', { reason: t(`errors.${session.close_error}`, { message: '' }) })}
            </p>
          )}
          <p className={`text-sm ${MUTED}`}>{t('agent.ended')}</p>
          {startControl(t('agent.startAgain'))}
        </div>
      ) : loom ? (
        <AgentConversation key={loom.id} projectKey={projectKey} itemNumber={itemNumber} session={loom} readOnly={closingNow} />
      ) : (
        !view.loom_error && <p className={`text-sm ${MUTED}`}>{t('agent.waitingForLoom')}</p>
      )}
      {archiveList}
      {startModal}
      {closing && <CloseAgentModal projectKey={projectKey} itemNumber={itemNumber} onClose={() => setClosing(false)} />}
    </div>
  )
}
