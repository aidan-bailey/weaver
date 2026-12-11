import { useTranslation } from 'react-i18next'
import { Maximize2, RotateCw } from 'lucide-react'
import type { Mockup } from '@/api/loomTypes'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { Tooltip } from '@/components/ui/Tooltip'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useAgentMockup } from '@/hooks/useAgentSession'
import { mockupFrameProps } from '@/utils/agentMockup'
import { paneNamespace, type DockItem } from '@/utils/agentDock'
import { getLocalizedError } from '@/utils/apiError'
import { formatRelativeTime } from '@/utils/duration'
import { BORDER, ERROR_TEXT, MUTED } from './styles'

interface AgentMockupProps {
  item: DockItem
  mockup: Mockup
  /** True while the mockup has the conversation's place: the widen button is then "Show chat". */
  widened: boolean
  onToggleWidened: () => void
  className?: string
}

/**
 * The brainstorm companion's screen beside the chat, or widened over it: a strip with the screen's name, when it
 * changed, a reload button and a widen (or "Show chat") button, over the page in a sandboxed frame. Mount it only
 * while it shows: its query has no `enabled` flag, so a mounted one reads the page.
 */
export function AgentMockup({ item, mockup, widened, onToggleWidened, className }: AgentMockupProps) {
  const { t } = useTranslation()
  const { activeNamespace } = useNamespaceContext()
  const ns = paneNamespace(item.namespace, activeNamespace?.slug)
  const { data, error, isFetching, refetch } = useAgentMockup(item.projectKey, item.itemNumber, { screen: mockup.screen, changed: mockup.changed, namespace: ns })

  return (
    <section aria-label={t('agentMockup.label')} className={className}>
      <div className={`mb-2 flex items-center gap-2 border-b pb-2 text-sm ${BORDER}`}>
        <span className="font-medium text-gray-900 dark:text-gray-100">{t('agentMockup.label')}</span>
        <span className={`min-w-0 truncate ${MUTED}`}>{mockup.screen}</span>
        <span className={`shrink-0 text-xs ${MUTED}`}>{formatRelativeTime(mockup.changed)}</span>
        <Tooltip content={t('agentMockup.reload')} className="relative ml-auto inline-flex shrink-0">
          <button
            type="button"
            onClick={() => void refetch()}
            aria-label={t('agentMockup.reload')}
            className="rounded p-1 text-gray-500 hover:bg-gray-100 hover:text-gray-700 dark:text-gray-400 dark:hover:bg-gray-700 dark:hover:text-gray-200"
          >
            <RotateCw className="h-4 w-4" aria-hidden />
          </button>
        </Tooltip>
        {widened ? (
          <Button variant="secondary" size="sm" onClick={onToggleWidened} className="shrink-0">{t('agentMockup.showChat')}</Button>
        ) : (
          <Tooltip content={t('agentMockup.widen')} className="relative inline-flex shrink-0">
            <button
              type="button"
              onClick={onToggleWidened}
              aria-label={t('agentMockup.widen')}
              className="rounded p-1 text-gray-500 hover:bg-gray-100 hover:text-gray-700 dark:text-gray-400 dark:hover:bg-gray-700 dark:hover:text-gray-200"
            >
              <Maximize2 className="h-4 w-4" aria-hidden />
            </button>
          </Tooltip>
        )}
      </div>
      <div className="min-h-0 flex-1">
        {isFetching && (!data || error) ? (
          <div className="flex justify-center py-8">
            <Spinner />
          </div>
        ) : error ? (
          <p className={`text-sm ${ERROR_TEXT}`}>{getLocalizedError(error, t, 'agentMockup.loadFailed')}</p>
        ) : data ? (
          <iframe
            {...mockupFrameProps(data.html)}
            key={`${mockup.screen}@${mockup.changed}`}
            title={t('agentMockup.frameTitle', { screen: mockup.screen })}
            className="h-full w-full border-0 bg-white"
          />
        ) : null}
      </div>
    </section>
  )
}
