import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Bot, Maximize2, X } from 'lucide-react'
import { AssistantResizeHandle } from '@/components/assistant/AssistantResizeHandle'
import { DOCK_ASIDE_CLASS, dockWidthStyle } from '@/components/ui/dockFrame'
import { Spinner } from '@/components/ui/Spinner'
import { useNavigationGuard } from '@/contexts/NavigationGuardContext'
import { useAgentDock } from '@/hooks/useAgentDock'
import { useDockWidth } from '@/hooks/useDockWidth'
import { SM_MEDIA_QUERY, useMediaQuery } from '@/hooks/useMediaQuery'
import { usePageScrollLock } from '@/hooks/usePageScrollLock'
import { useRefreshStaleAgentRows } from '@/hooks/useRefreshStaleAgentRows'
import { AGENT_DOCK_WIDTH_PREF } from '@/utils/agentDock'
import { getLocalizedError } from '@/utils/apiError'
import { workspacePath } from '@/utils/agentWorkspace'
import { itemPath } from '@/utils/globalView'
import { AgentSessionList } from './AgentSessionList'
import { AgentSessionPane } from './AgentSessionPane'

/**
 * The Agents dock: a column beside any page with a strip of the user's agents and the chat of the
 * one shown. Mount it only while the dock is open, so a closed dock polls nothing.
 */
export function AgentDock(): ReactElement {
  const { t } = useTranslation()
  const { guardedNavigate } = useNavigationGuard()
  const { setOpen, item, mine, mineError } = useAgentDock()
  const { width, onResize, onCommit, onReset } = useDockWidth(AGENT_DOCK_WIDTH_PREF)

  useRefreshStaleAgentRows(item, mine)
  // Below sm the dock covers the whole page, which must not scroll behind it.
  usePageScrollLock(!useMediaQuery(SM_MEDIA_QUERY))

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
          onClick={() => guardedNavigate(workspacePath(item))}
          aria-label={t('agentDock.expand')}
          data-testid="agent-dock-expand"
          className="rounded-md p-1 text-gray-500 hover:bg-gray-100 dark:text-gray-400 dark:hover:bg-gray-800"
        >
          <Maximize2 className="h-4 w-4" />
        </button>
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

      {/* Its content shrinks to fit. It scrolls only when even the smallest layout is taller than the dock,
          so nothing ends up out of reach. */}
      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto overscroll-contain px-4 py-3">
        {item ? (
          <AgentSessionPane
            key={`${item.namespace}/${item.projectKey}-${item.itemNumber}`}
            namespace={item.namespace}
            projectKey={item.projectKey}
            itemNumber={item.itemNumber}
          />
        ) : mine && mine.length === 0 ? (
          <p className="py-3 text-sm text-gray-500 dark:text-gray-400">{t('agentDock.empty')}</p>
        ) : mineError ? (
          <p className="py-3 text-sm text-red-600 dark:text-red-400" role="alert">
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
