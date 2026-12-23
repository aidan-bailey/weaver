import { useMemo } from 'react'
import { Link, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import type { ActiveAgentSession } from '@/api/agentSessions'
import { AgentMark } from '@/components/agent/AgentMark'
import { AgentChatRow } from '@/components/agent/AgentChatRow'
import { AgentOpenItemLink } from '@/components/agent/AgentOpenItemLink'
import { AgentAccountBar } from '@/components/agent/AgentAccountBar'
import { AgentCost } from '@/components/agent/AgentCost'
import { AgentRowClose } from '@/components/agent/AgentRowClose'
import { CloseFinishedButton } from '@/components/agent/CloseFinished'
import { CLOSE_FINISHED_BUTTON_CLASS, ITEM_CELL, WIDE_CELL } from '@/components/agent/styles'
import { AgentWorkspaceLink } from '@/components/agent/AgentWorkspaceLink'
import { AgentStatusBadge } from '@/components/agent/AgentStatusBadge'
import { Spinner } from '@/components/ui/Spinner'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useActiveAgentSessions, useLoomSettings, useMyAgentSessions } from '@/hooks/useAgentSession'
import { useAgentChats } from '@/hooks/useAssistant'
import { useDockHalves } from '@/hooks/useDock'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { agentsInScope, chatsInProject } from '@/utils/agentChats'
import { workspacePath } from '@/utils/agentWorkspace'
import { finishedAgents } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import { formatRelativeTime } from '@/utils/duration'

const TH_CLASS = 'px-3 py-3 text-start text-xs font-medium text-gray-500 dark:text-gray-400 uppercase'
const TD_CLASS = 'px-3 py-3 text-sm align-top'

/** The project's active agent sessions: which item each works on, where, in what state, since when. */
export function ProjectAgentsPage() {
  const { t } = useTranslation()
  const { projectKey = '' } = useParams<{ projectKey: string }>()
  const { enabled } = useLoomSettings()
  const { activeNamespace } = useNamespaceContext()
  const { data: sessions, isLoading, error } = useActiveAgentSessions(projectKey)
  const { assistant } = useDockHalves()
  const { data: chats, isLoading: chatsLoading, error: chatsError } = useAgentChats(assistant)
  const namespaceSlug = activeNamespace?.slug ?? 'default'
  const chatRows = useMemo(() => chatsInProject(chats ?? [], namespaceSlug, projectKey), [chats, namespaceSlug, projectKey])
  const loomRows = sessions ?? []
  // The user's own finished agents in this project, for "Close finished agents": the table's rows carry no permission to close.
  const { data: mine } = useMyAgentSessions(enabled)
  const finished = useMemo(() => finishedAgents(agentsInScope(mine ?? [], { project: [`${namespaceSlug}/${projectKey}`] })), [mine, namespaceSlug, projectKey])
  const errorLine = error ? (
    <p className="text-sm text-red-600 dark:text-red-400">{getLocalizedError(error, t, 'agents.loadFailed')}</p>
  ) : null

  return (
    <div className="max-w-5xl mx-auto space-y-6">
      <div className="sticky-page-header [--page-header-gap:1.5rem] flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 grow basis-40">
          <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100">{t('agents.title')}</h2>
          <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('agents.pageDescription')}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <CloseFinishedButton agents={finished} className={CLOSE_FINISHED_BUTTON_CLASS} />
          <AgentWorkspaceLink />
        </div>
      </div>
      <AgentAccountBar scope={{ project: [`${namespaceSlug}/${projectKey}`] }} />
      {!enabled && !assistant ? (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('agents.loomOff')}</p>
      ) : ((enabled && isLoading) || (assistant && chatsLoading)) && chatRows.length === 0 && loomRows.length === 0 ? (
        <div className="flex items-center justify-center py-12">
          <Spinner />
        </div>
      ) : error && chatRows.length === 0 ? (
        errorLine
      ) : assistant && chatsError && chatRows.length === 0 && loomRows.length === 0 ? (
        <p className="text-sm text-red-600 dark:text-red-400">{getLocalizedError(chatsError, t, 'agents.loadFailed')}</p>
      ) : chatRows.length === 0 && loomRows.length === 0 ? (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('agents.empty')}</p>
      ) : (
        <>
          {errorLine}
          <div className="relative overflow-x-auto rounded-lg border border-gray-200 dark:border-gray-700">
            <table className="w-full md:min-w-[928px]">
              <thead className="bg-gray-50 dark:bg-gray-800">
                <tr>
                  <th className={TH_CLASS}>{t('agents.column.item')}</th>
                  <th className={`${TH_CLASS} ${WIDE_CELL} w-56`}>{t('agents.column.repository')}</th>
                  <th className={`${TH_CLASS} w-44`}>{t('agents.column.status')}</th>
                  <th className={`${TH_CLASS} ${WIDE_CELL} w-32`}>{t('agents.column.started')}</th>
                  <th className={`${TH_CLASS} ${WIDE_CELL} w-40`}>{t('agents.column.cost')}</th>
                  <th className={`${TH_CLASS} ${WIDE_CELL} w-32`}>
                    <span className="sr-only">{t('agents.column.actions')}</span>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-gray-200 dark:divide-gray-700">
                {chatRows.map((c) => (
                  <AgentChatRow key={c.id} tab={c} global={false} />
                ))}
                {loomRows.map((s) => (
                  <AgentRow key={s.id} projectKey={projectKey} namespace={namespaceSlug} session={s} />
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
    </div>
  )
}

function AgentRow({ projectKey, namespace, session }: { projectKey: string; namespace: string; session: ActiveAgentSession }) {
  const { i18n } = useTranslation()
  const { p } = useNamespacePath()
  const displayId = `${projectKey}-${session.item_number}`
  return (
    <tr data-testid="agent-row" className="bg-white dark:bg-gray-900">
      <td className={`${TD_CLASS} ${ITEM_CELL}`}>
        <div className="flex min-w-0 items-start gap-1 md:items-center">
          <Link
            to={workspacePath({ namespace, projectKey, itemNumber: session.item_number })}
            className="flex min-w-0 flex-col text-gray-900 hover:text-indigo-600 dark:text-gray-100 dark:hover:text-indigo-400 md:flex-row md:gap-2"
          >
            <span className="shrink-0 font-mono text-gray-500 dark:text-gray-400">{displayId}</span>
            <span className="break-words md:truncate">{session.item_title}</span>
          </Link>
          <AgentOpenItemLink to={p(`/projects/${projectKey}/items/${session.item_number}`)} displayId={displayId} />
        </div>
        {session.agent && <AgentMark agent={session.agent} className="mt-0.5 text-xs text-gray-500 dark:text-gray-400" />}
      </td>
      <td className={`${TD_CLASS} ${WIDE_CELL} text-gray-700 dark:text-gray-300 break-all`}>{session.repository_name ?? '—'}</td>
      <td className={`${TD_CLASS} whitespace-nowrap`}>
        <AgentStatusBadge session={session} />
        {session.wait_reason && (
          <p className="mt-1 whitespace-normal text-xs text-gray-500 dark:text-gray-400">{session.wait_reason}</p>
        )}
      </td>
      <td className={`${TD_CLASS} ${WIDE_CELL} whitespace-nowrap text-gray-700 dark:text-gray-300`}>
        <span className="relative group/started cursor-default">
          {formatRelativeTime(session.created_at)}
          <span className="pointer-events-none absolute right-0 top-full mt-1 z-10 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/started:opacity-100 transition-opacity">
            {new Date(session.created_at).toLocaleString(i18n.language)}
          </span>
        </span>
      </td>
      <td className={`${TD_CLASS} ${WIDE_CELL} whitespace-nowrap text-gray-700 dark:text-gray-300`}>
        <AgentCost usage={session.usage} />
      </td>
      <td className={`${TD_CLASS} ${WIDE_CELL}`}>
        <AgentRowClose session={session} projectKey={projectKey} itemNumber={session.item_number} namespace={namespace} displayId={displayId} />
      </td>
    </tr>
  )
}
