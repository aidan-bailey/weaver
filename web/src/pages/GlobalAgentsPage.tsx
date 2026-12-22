import { useMemo } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useLoomSettings, useMyAgentSessions } from '@/hooks/useAgentSession'
import { useAgentChats } from '@/hooks/useAssistant'
import { useDockHalves } from '@/hooks/useDock'
import { useGlobalAgentSessions } from '@/hooks/useGlobal'
import { useGlobalScope } from '@/hooks/useGlobalScope'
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
import { GlobalPageBody, GlobalPageHeader } from '@/components/GlobalPage'
import { NamespaceBadge } from '@/components/NamespaceBadge'
import { Tooltip } from '@/components/ui/Tooltip'
import { agentsInScope, chatsInScope } from '@/utils/agentChats'
import { finishedAgents } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import { workspacePath } from '@/utils/agentWorkspace'
import { itemPath } from '@/utils/globalView'
import { formatRelativeTime } from '@/utils/duration'

const TH_CLASS = 'px-3 py-3 text-start text-xs font-medium text-gray-500 dark:text-gray-400 uppercase'
const TD_CLASS = 'px-3 py-3 text-sm align-top'

/** Active agent sessions across the scope. The sidebar links here only while loom is on; a direct visit with loom off gets an empty state. */
export function GlobalAgentsPage() {
  const { t, i18n } = useTranslation()
  const { enabled } = useLoomSettings()
  const { isGlobal, scope, scopeLabel, selected, setSelected, namespaces } = useGlobalScope()

  const query = useGlobalAgentSessions(scope, enabled)
  const sessions = useMemo(() => query.data?.pages.flatMap((page) => page.data) ?? [], [query.data])
  // The user's own agents, for "Close finished agents": the table's rows carry no permission to close.
  const { data: mine } = useMyAgentSessions(enabled)
  const finished = useMemo(() => finishedAgents(agentsInScope(mine ?? [], scope)), [mine, scope])
  const { assistant } = useDockHalves()
  const { data: chats, isLoading: chatsLoading, error: chatsError } = useAgentChats(assistant)
  const chatRows = useMemo(() => chatsInScope(chats ?? [], scope), [chats, scope])
  // A chat list that failed shows as the page's error only when nothing else lists, so it never hides loom rows.
  const chatsFailure = assistant && chatRows.length === 0 && sessions.length === 0 ? chatsError : null

  return (
    <div className="space-y-4">
      <GlobalPageHeader
        title={t('global.agents.title')}
        scopeLabel={scopeLabel}
        isGlobal={isGlobal}
        namespaces={namespaces}
        selected={selected}
        onSelectedChange={setSelected}
      >
        <CloseFinishedButton agents={finished} className={CLOSE_FINISHED_BUTTON_CLASS} />
        <AgentWorkspaceLink />
      </GlobalPageHeader>

      <AgentAccountBar scope={scope} />

      {!enabled && !assistant ? (
        <div className="border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-6 text-center">
          <p className="text-sm text-gray-500 dark:text-gray-400">{t('agents.loomOff')}</p>
        </div>
      ) : (
        <>
          {enabled && query.error && chatRows.length > 0 && (
            <p className="text-sm text-red-600 dark:text-red-400">{getLocalizedError(query.error, t, 'agents.loadFailed')}</p>
          )}
          <GlobalPageBody
            isLoading={(enabled && query.isLoading) || (assistant && chatsLoading)}
            error={chatRows.length ? null : ((enabled ? query.error : null) ?? chatsFailure)}
            errorKey="agents.loadFailed"
            isEmpty={sessions.length === 0 && chatRows.length === 0}
            emptyMessage={t('global.agents.empty')}
            hasNextPage={query.hasNextPage}
            isFetchingNextPage={query.isFetchingNextPage}
            onLoadMore={() => void query.fetchNextPage()}
          >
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
                    <AgentChatRow key={c.id} tab={c} global />
                  ))}
                  {sessions.map((s) => (
                    <tr key={s.id} data-testid="agent-row" className="bg-white dark:bg-gray-900">
                      <td className={`${TD_CLASS} ${ITEM_CELL}`}>
                        <div className="flex min-w-0 items-start gap-1">
                          <Link
                            to={workspacePath({ namespace: s.namespace_slug, projectKey: s.project_key, itemNumber: s.item_number })}
                            className="block min-w-0 space-y-0.5 text-gray-900 hover:text-indigo-600 dark:text-gray-100 dark:hover:text-indigo-400"
                          >
                            <NamespaceBadge slug={s.namespace_slug} name={s.namespace_name} icon={s.namespace_icon} color={s.namespace_color} displayId={s.display_id} />
                            <span className="block break-words md:truncate">{s.item_title}</span>
                            {s.agent && <AgentMark agent={s.agent} className="text-xs text-gray-500 dark:text-gray-400" />}
                          </Link>
                          <AgentOpenItemLink to={itemPath(s.namespace_slug, s.project_key, s.item_number)} displayId={s.display_id} />
                        </div>
                      </td>
                      <td className={`${TD_CLASS} ${WIDE_CELL} text-gray-700 dark:text-gray-300 break-all`}>{s.repository_name ?? '—'}</td>
                      <td className={`${TD_CLASS} whitespace-nowrap`}>
                        <AgentStatusBadge session={s} />
                        {s.wait_reason && <p className="mt-1 whitespace-normal text-xs text-gray-500 dark:text-gray-400">{s.wait_reason}</p>}
                      </td>
                      <td className={`${TD_CLASS} ${WIDE_CELL} whitespace-nowrap text-gray-700 dark:text-gray-300`}>
                        <Tooltip content={new Date(s.created_at).toLocaleString(i18n.language)}>
                          <span className="cursor-default">{formatRelativeTime(s.created_at)}</span>
                        </Tooltip>
                      </td>
                      <td className={`${TD_CLASS} ${WIDE_CELL} whitespace-nowrap text-gray-700 dark:text-gray-300`}>
                        <AgentCost usage={s.usage} />
                      </td>
                      <td className={`${TD_CLASS} ${WIDE_CELL}`}>
                        <AgentRowClose session={s} projectKey={s.project_key} itemNumber={s.item_number} namespace={s.namespace_slug} displayId={s.display_id} />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </GlobalPageBody>
        </>
      )}
    </div>
  )
}
