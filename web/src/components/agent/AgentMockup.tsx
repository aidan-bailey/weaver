import { useTranslation } from 'react-i18next'
import type { Mockup } from '@/api/loomTypes'
import { Spinner } from '@/components/ui/Spinner'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useAgentMockup } from '@/hooks/useAgentSession'
import { mockupBodyState, mockupFrameProps } from '@/utils/agentMockup'
import { paneNamespace, type DockItem } from '@/utils/agentDock'
import { getLocalizedError } from '@/utils/apiError'
import { formatRelativeTime } from '@/utils/duration'
import { BORDER, ERROR_TEXT, MUTED } from '@/components/ui/styles'

interface AgentMockupBodyProps {
  item: DockItem
  mockup: Mockup
}

/**
 * The Mockup tab's body: the brainstorm companion's screen name and when it changed, over the page in a sandboxed
 * frame. The side panel's strip holds the reload and widen buttons. Mount it only while the Mockup tab shows: its
 * query has no `enabled` flag, so a mounted one reads the page, and the frame is never mounted in a hidden container.
 */
export function AgentMockupBody({ item, mockup }: AgentMockupBodyProps) {
  const { t } = useTranslation()
  const { activeNamespace } = useNamespaceContext()
  const ns = paneNamespace(item.namespace, activeNamespace?.slug)
  const { data, error, isFetching } = useAgentMockup(item.projectKey, item.itemNumber, { screen: mockup.screen, changed: mockup.changed, namespace: ns })
  const state = mockupBodyState({ data, error, isFetching })

  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className={`mb-2 flex items-center gap-2 border-b pb-2 text-sm ${BORDER}`}>
        <span className={`min-w-0 truncate ${MUTED}`}>{mockup.screen}</span>
        <span className={`shrink-0 text-xs ${MUTED}`}>{formatRelativeTime(mockup.changed)}</span>
      </div>
      <div className="min-h-0 flex-1">
        {state === 'spinner' ? (
          <div className="flex justify-center py-8">
            <Spinner />
          </div>
        ) : state === 'error' ? (
          <p className={`text-sm ${ERROR_TEXT}`}>{getLocalizedError(error, t, 'agentMockup.loadFailed')}</p>
        ) : (
          data && (
            <iframe
              {...mockupFrameProps(data.html)}
              key={`${mockup.screen}@${mockup.changed}`}
              title={t('agentMockup.frameTitle', { screen: mockup.screen })}
              className="h-full w-full border-0 bg-white"
            />
          )
        )}
      </div>
    </div>
  )
}
