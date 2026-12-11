import { useTranslation } from 'react-i18next'
import { RotateCw } from 'lucide-react'
import type { Mockup } from '@/api/loomTypes'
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
  className?: string
}

/**
 * The brainstorm companion's screen beside the chat: a strip with the screen's name, when it changed and a
 * reload button, over the page in a sandboxed frame. Mount it only while it shows: its query has no `enabled`
 * flag, so a mounted one reads the page.
 */
export function AgentMockup({ item, mockup, className }: AgentMockupProps) {
  const { t } = useTranslation()
  const { activeNamespace } = useNamespaceContext()
  const ns = paneNamespace(item.namespace, activeNamespace?.slug)
  const { data, error, refetch } = useAgentMockup(item.projectKey, item.itemNumber, { changed: mockup.changed, namespace: ns })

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
      </div>
      <div className="min-h-0 flex-1">
        {error ? (
          <p className={`text-sm ${ERROR_TEXT}`}>{getLocalizedError(error, t, 'agentMockup.loadFailed')}</p>
        ) : data ? (
          <iframe
            {...mockupFrameProps(data.html)}
            key={mockup.changed}
            title={t('agentMockup.frameTitle', { screen: mockup.screen })}
            className="h-full w-full border-0 bg-white"
          />
        ) : (
          <div className="flex justify-center py-8">
            <Spinner />
          </div>
        )}
      </div>
    </section>
  )
}
