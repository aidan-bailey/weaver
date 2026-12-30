import { memo, useState, type ReactElement, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ExternalLink } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { useAuth } from '@/contexts/AuthContext'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useAgentArchives, useAgentSession, useLoomSettings } from '@/hooks/useAgentSession'
import { useAgentCanManage } from '@/hooks/useAgentCanManage'
import { useAgentLiveStream } from '@/hooks/useAgentLive'
import { useDockActions } from '@/hooks/useDock'
import { useWorkItem } from '@/hooks/useWorkItems'
import { paneNamespace } from '@/utils/agentDock'
import { AgentMark } from '@/components/agent/AgentMark'
import { agentLaunchValueLabel, agentStartableBy, canCloseAgent, isClosing, isLive, loomSessionUrl } from '@/utils/agentSession'
import { toUrlSegment } from '@/utils/namespaceUrl'
import { AgentCost } from './AgentCost'
import { AgentArchives } from './AgentArchives'
import { AgentClosing } from './AgentClosing'
import { AgentConversation } from './AgentConversation'
import { AgentQueuedStart } from './AgentQueuedStart'
import { AgentStatusBadge } from './AgentStatusBadge'
import { CloseAgentModal } from './CloseAgentModal'
import { StartAgentModal } from './StartAgentModal'
import { itemLoadError } from './itemLoadError'
import { AgentBranchHead, AgentPR, AgentPullRequestLink, AgentWhereabouts } from './AgentWhereabouts'
import { ATTENTION, ERROR_TEXT, MUTED } from '@/components/ui/styles'

interface AgentSessionPaneProps {
  /** The item's real namespace slug, never the URL segment. */
  namespace: string
  projectKey: string
  itemNumber: number
  /** Shown in the conversation's place while the session is live (the Agents workspace's widened mockup); the dock passes none. */
  cover?: ReactNode
}

/**
 * One item's agent chat, filling the column the Agents dock gives it: the session's state, its
 * conversation, asks and reply box. Key it by item, so its local state resets on a switch of item.
 * Memoized on its plain props, so the dock's re-render on each poll of its lists passes it by.
 */
export const AgentSessionPane = memo(function AgentSessionPane({ namespace, projectKey, itemNumber, cover }: AgentSessionPaneProps): ReactElement {
  const { t } = useTranslation()
  const { user } = useAuth()
  const { activeNamespace } = useNamespaceContext()
  const { getDraft, saveDraft } = useDockActions()
  // The active namespace's requests share the item page's cache entries, so they pass no namespace.
  const ns = paneNamespace(namespace, activeNamespace?.slug)
  const { enabled: loomEnabled, webUrl } = useLoomSettings()
  // The item's live stream: its signals refetch the view and the chat, and slow their polls.
  useAgentLiveStream(loomEnabled ? { projectKey, itemNumber, namespace: ns } : null)
  const { data: view, isLoading, error } = useAgentSession(projectKey, itemNumber, { enabled: loomEnabled, tabOpen: true, namespace: ns })
  const { data: archives } = useAgentArchives(projectKey, itemNumber, loomEnabled, view?.session?.ended_at, ns)
  const { data: item } = useWorkItem(projectKey, itemNumber, ns)
  const { canManage, roleKnown } = useAgentCanManage(projectKey, ns)
  const [starting, setStarting] = useState(false)
  const [closing, setClosing] = useState(false)
  // The session the earlier sessions were opened for, so a new session (after an end and a Start) opens on its chat.
  const [earlierFor, setEarlierFor] = useState<string | null>(null)
  const showEarlier = view?.session != null && earlierFor === view.session.id

  const isAssignee = agentStartableBy(item?.assignee_id, user?.id)
  const displayId = item?.display_id ?? `${projectKey}-${itemNumber}`

  const startModal = starting && (
    <StartAgentModal
      projectKey={projectKey}
      itemNumber={itemNumber}
      namespace={ns}
      displayId={displayId}
      onClose={() => setStarting(false)}
      onStarted={() => setStarting(false)}
    />
  )

  const startControl = (label: string) =>
    canManage &&
    (isAssignee ? (
      <Button onClick={() => setStarting(true)}>{label}</Button>
    ) : (
      <p className={`text-xs ${MUTED}`}>{t('agent.assignToStart')}</p>
    ))

  if (isLoading) {
    return (
      <div className="flex min-h-0 flex-1 items-center justify-center">
        <Spinner />
      </div>
    )
  }
  if (error) {
    return (
      <div className="flex min-h-0 flex-1 flex-col">
        <p className={`text-sm ${ERROR_TEXT}`}>{itemLoadError(error, t, 'agent.loadFailed')}</p>
      </div>
    )
  }

  // No session: none yet, or only a pending start (a queued one waiting for loom, which has no row until a try lands).
  if (!view || !view.session) {
    return (
      <div className="flex min-h-0 flex-1 flex-col gap-3">
        <div className="min-h-0 flex-1 space-y-3 overflow-y-auto overscroll-contain py-6 text-center">
          <p className={`text-sm ${MUTED}`}>{t('agent.empty')}</p>
          <AgentQueuedStart queuedStart={view?.queued_start} live={false} />
          {startControl(t('agent.start'))}
        </div>
        {startModal}
      </div>
    )
  }

  const { session, loom } = view
  const live = isLive(session)
  const closingNow = isClosing(session)
  const archiveCount = archives?.length ?? 0
  const archiveList = archiveCount > 0 && (
    <AgentArchives projectKey={projectKey} itemNumber={itemNumber} namespace={ns} archives={archives ?? []} />
  )
  // A cover (the widened mockup) wins over the earlier sessions: it is never mounted in a hidden container, and the
  // earlier-sessions button is not offered under it. The choice is kept, so the list is back when the cover goes.
  const covered = cover != null
  const earlierOpen = live && showEarlier && archiveCount > 0 && !covered
  const link = loomSessionUrl(webUrl, session.loom_session_id)
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <AgentStatusBadge session={session} testId="agent-pane-status" />
        {session.agent && <AgentMark agent={session.agent} className="text-xs text-gray-500 dark:text-gray-400" />}
        <span className="text-sm font-medium text-gray-900 dark:text-gray-100">{session.title}</span>
        <AgentBranchHead branch={session.branch || loom?.branch || null} head={session.head} />
        {session.pr && <AgentPR pr={session.pr} />}
        {view.pull_request && (
          <AgentPullRequestLink pr={view.pull_request} projectBase={`/${toUrlSegment(namespace)}/projects/${projectKey}`} />
        )}
        {session.model && <span className={`font-mono text-xs ${MUTED}`}>{t('agent.sessionModel', { model: agentLaunchValueLabel(session.model, t) })}</span>}
        {session.effort && <span className={`font-mono text-xs ${MUTED}`}>{t('agent.sessionEffort', { effort: agentLaunchValueLabel(session.effort, t) })}</span>}
        {session.usage && <span className={`text-xs ${MUTED}`}><AgentCost usage={session.usage} /></span>}
        {canCloseAgent(session, canManage) && (
          <Button variant="secondary" size="sm" onClick={() => setClosing(true)}>{t('agent.close.button')}</Button>
        )}
        {live && archiveCount > 0 && !covered && (
          <Button variant="ghost" size="sm" aria-expanded={earlierOpen} onClick={() => setEarlierFor(showEarlier ? null : session.id)}>
            {earlierOpen ? t('agentDock.backToChat') : t('agentDock.earlier', { count: archiveCount })}
          </Button>
        )}
        {link && (
          <a href={link} target="_blank" rel="noopener noreferrer" className="-my-1 ml-auto inline-flex items-center gap-1 py-1 text-sm text-indigo-600 dark:text-indigo-400 hover:underline">
            {t('agent.openInLoom')}
            <ExternalLink className="h-3.5 w-3.5" />
          </a>
        )}
      </div>
      {live && <AgentWhereabouts session={session} />}
      {live && view.loom_error && (
        <p className={`rounded-md border p-2 text-sm ${ATTENTION}`}>
          {t('agent.loomError', { reason: t(`errors.${view.loom_error}`) })}
        </p>
      )}
      {live && (
        <AgentClosing projectKey={projectKey} itemNumber={itemNumber} namespace={ns} session={session} loom={loom} canManage={canManage} />
      )}
      {live && <AgentQueuedStart queuedStart={view.queued_start} live={live} />}
      {!live ? (
        <div className="min-h-0 flex-1 space-y-3 overflow-y-auto overscroll-contain">
          <AgentQueuedStart queuedStart={view.queued_start} live={live} />
          {session.close_step === 'failed' && session.close_error && (
            // A close_error's key may carry a {{message}} placeholder (loom_rejected) it has no value for.
            <p className={`text-sm ${ERROR_TEXT}`}>
              {t('agent.close.failed', { reason: t(`errors.${session.close_error}`, { message: '' }) })}
            </p>
          )}
          <p className={`text-sm ${MUTED}`}>{t('agent.ended')}</p>
          <AgentWhereabouts session={session} />
          {startControl(t('agent.startAgain'))}
          {archiveList}
        </div>
      ) : (
        <>
          {/* Hidden, not unmounted, while the earlier sessions show: the chat keeps its scroll and its reply draft. */}
          <div className={earlierOpen ? 'hidden' : 'flex min-h-0 flex-1 flex-col'}>
            {loom ? (
              <AgentConversation
                key={loom.id}
                sessionKey={session.id}
                projectKey={projectKey}
                itemNumber={itemNumber}
                namespace={ns}
                session={loom}
                readOnly={closingNow || !roleKnown}
                canAnswer={canManage || !roleKnown}
                cover={cover}
                replyDraft={{ initialText: getDraft(session.id), onTextChange: (text) => saveDraft(session.id, text) }}
              />
            ) : (
              !view.loom_error && <p className={`text-sm ${MUTED}`}>{t('agent.waitingForLoom')}</p>
            )}
          </div>
          {earlierOpen && <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">{archiveList}</div>}
        </>
      )}
      {startModal}
      {closing && <CloseAgentModal projectKey={projectKey} itemNumber={itemNumber} namespace={ns} onClose={() => setClosing(false)} />}
    </div>
  )
})
