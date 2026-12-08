import { useEffect, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { useQueryClient } from '@tanstack/react-query'
import { Bot, X } from 'lucide-react'
import { AssistantResizeHandle } from '@/components/assistant/AssistantResizeHandle'
import { DOCK_ASIDE_CLASS, dockWidthStyle } from '@/components/ui/dockFrame'
import { Spinner } from '@/components/ui/Spinner'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useNavigationGuard } from '@/contexts/NavigationGuardContext'
import { MY_AGENTS_KEY, NEEDS_YOU_KEY, useAgentSession } from '@/hooks/useAgentSession'
import { useAgentDock } from '@/hooks/useAgentDock'
import { useDockWidth } from '@/hooks/useDockWidth'
import { AGENT_DOCK_WIDTH_PREF, dockItemOfRow, paneNamespace, rowOutOfDate, sameDockItem } from '@/utils/agentDock'
import { getLocalizedError } from '@/utils/apiError'
import { itemPath } from '@/utils/globalView'
import { AgentSessionList } from './AgentSessionList'
import { AgentSessionPane } from './AgentSessionPane'

/**
 * The Agents dock: a column beside any page with a strip of the user's agents and the chat of the
 * one shown. Mount it only while the dock is open, so a closed dock polls nothing.
 */
export function AgentDock(): ReactElement {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const { guardedNavigate } = useNavigationGuard()
  const { activeNamespace } = useNamespaceContext()
  const { setOpen, item, mine, mineError } = useAgentDock()
  const { width, onResize, onCommit, onReset } = useDockWidth(AGENT_DOCK_WIDTH_PREF)

  // The shown agent's own view is polled faster than the strip, so when it disagrees with the strip's
  // row the lists are stale: refetch them. This is the pane's cache entry, so it costs no request.
  const { data: view } = useAgentSession(item?.projectKey ?? '', item?.itemNumber ?? 0, {
    enabled: !!item,
    tabOpen: true,
    namespace: item ? paneNamespace(item.namespace, activeNamespace?.slug) : undefined,
  })
  const row = mine?.find((r) => sameDockItem(dockItemOfRow(r), item))
  const stale = rowOutOfDate(row, view)
  useEffect(() => {
    if (!stale) return
    void qc.invalidateQueries({ queryKey: MY_AGENTS_KEY })
    void qc.invalidateQueries({ queryKey: NEEDS_YOU_KEY })
  }, [stale, qc])

  return (
    <aside aria-label={t('agentDock.title')} className={DOCK_ASIDE_CLASS} style={dockWidthStyle(width)} data-testid="agent-dock">
      <AssistantResizeHandle
        width={width}
        onResize={onResize}
        onCommit={onCommit}
        onReset={onReset}
        label={t('agentDock.resize')}
        testId="agent-dock-resize"
      />
      <header className="flex items-center gap-2 border-b border-gray-200 px-4 py-2.5 dark:border-gray-700">
        <Bot className="h-4 w-4 text-indigo-600 dark:text-indigo-400" aria-hidden />
        <h2 className="flex-1 text-sm font-semibold text-gray-900 dark:text-gray-100">{t('agentDock.title')}</h2>
        <button
          type="button"
          onClick={() => setOpen(false)}
          aria-label={t('agentDock.close')}
          className="rounded-md p-1 text-gray-500 hover:bg-gray-100 dark:text-gray-400 dark:hover:bg-gray-800"
        >
          <X className="h-4 w-4" />
        </button>
      </header>

      {mine && mine.length > 0 && (
        <AgentSessionList
          rows={mine}
          current={item}
          onPick={(r) => guardedNavigate(itemPath(r.namespace_slug, r.project_key, r.item_number))}
        />
      )}

      <div className="flex min-h-0 flex-1 flex-col">
        {item ? (
          <AgentSessionPane
            key={`${item.namespace}/${item.projectKey}-${item.itemNumber}`}
            namespace={item.namespace}
            projectKey={item.projectKey}
            itemNumber={item.itemNumber}
          />
        ) : mine && mine.length === 0 ? (
          <p className="px-4 py-6 text-sm text-gray-500 dark:text-gray-400">{t('agentDock.empty')}</p>
        ) : mineError ? (
          <p className="px-4 py-6 text-sm text-red-600 dark:text-red-400" role="alert">
            {getLocalizedError(mineError, t, 'agentDock.loadFailed')}
          </p>
        ) : (
          <div className="flex flex-1 items-center justify-center">
            <Spinner />
          </div>
        )}
      </div>
    </aside>
  )
}
