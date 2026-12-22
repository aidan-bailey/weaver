import { useId, type ReactElement } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { ArrowUpRight, ChevronRight } from 'lucide-react'
import type { Mockup } from '@/api/loomTypes'
import { Spinner } from '@/components/ui/Spinner'
import { markdownComponents } from '@/components/ui/markdownComponents'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useWorkItem } from '@/hooks/useWorkItems'
import { paneNamespace, type DockItem } from '@/utils/agentDock'
import { getLocalizedError } from '@/utils/apiError'
import type { PanelTab } from '@/utils/agentPanel'
import { itemPath } from '@/utils/globalView'
import { ChangeCounts } from '@/components/ui/ChangeCounts'
import { BORDER, ERROR_TEXT, MUTED } from '@/components/ui/styles'

interface AgentItemHeaderProps {
  item: DockItem
  /** The title from the agent's row, shown until the item itself loads. */
  rowTitle?: string
  descriptionOpen: boolean
  onToggleDescription: () => void
  /**
   * While the side panel isn't on screen and the session is live: buttons that open it on a tab. "Mockup" shows while
   * `mockup` is non-null, with a dot and "new" in its accessible name while it is fresh; "Design" and "Plan" while
   * `design` and `plan` are true; "Changes" always, with the counts when they are above 0; "Jobs" while `showJobs`,
   * with the live count `jobs` when it is above 0. The order is Mockup, Design, Plan, Changes, Jobs.
   */
  panelButtons?: {
    mockup: Mockup | null
    design: boolean
    plan: boolean
    added: number
    removed: number
    jobs: number
    showJobs: boolean
    onOpen: (tab: PanelTab) => void
  }
}

const PANEL_BUTTON = `relative shrink-0 rounded-md border px-2 py-1 text-xs font-medium text-gray-700 hover:bg-gray-50 dark:text-gray-200 dark:hover:bg-gray-700 ${BORDER}`

/** The shown agent's item: its display ID and title, a link to the item, and its description behind a disclosure. */
export function AgentItemHeader({ item, rowTitle, descriptionOpen, onToggleDescription, panelButtons }: AgentItemHeaderProps): ReactElement {
  const { t } = useTranslation()
  const regionId = useId()
  const { activeNamespace } = useNamespaceContext()
  // The pane's own call, so the two share one cache entry.
  const ns = paneNamespace(item.namespace, activeNamespace?.slug)
  const { data, error, isLoading } = useWorkItem(item.projectKey, item.itemNumber, ns)
  const title = data?.title ?? rowTitle

  return (
    <header className={`mb-3 border-b pb-2 ${BORDER}`}>
      <div className="flex items-center gap-2">
        <span className={`shrink-0 font-mono text-sm ${MUTED}`}>{data?.display_id ?? `${item.projectKey}-${item.itemNumber}`}</span>
        {title !== undefined && <h2 className="min-w-0 line-clamp-2 break-words text-base font-semibold text-gray-900 dark:text-gray-100">{title}</h2>}
        <Link
          to={itemPath(item.namespace, item.projectKey, item.itemNumber)}
          className="-my-1 ml-auto flex shrink-0 items-center gap-1 py-1 text-sm text-indigo-600 hover:underline dark:text-indigo-400"
        >
          {t('agentWorkspace.openItem')}
          <ArrowUpRight className="h-4 w-4" aria-hidden />
        </Link>
      </div>
      {/* Under the title, not beside it: beside it they leave a phone's title no width. */}
      <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1">
        <button
          type="button"
          onClick={onToggleDescription}
          aria-expanded={descriptionOpen}
          aria-controls={regionId}
          className={`flex items-center gap-1 py-1 text-xs font-medium ${MUTED} hover:text-gray-700 dark:hover:text-gray-200`}
        >
          <ChevronRight className={`h-3.5 w-3.5 transition-transform ${descriptionOpen ? 'rotate-90' : ''}`} aria-hidden />
          {t('workitems.detail.description')}
        </button>
        {panelButtons && (
          <div className="ml-auto flex flex-wrap items-center gap-2">
            {panelButtons.mockup && (
              <button type="button" onClick={() => panelButtons.onOpen('mockup')} className={PANEL_BUTTON}>
                {t('agentMockup.label')}
                {panelButtons.mockup.fresh && (
                  <>
                    <span aria-hidden className="absolute -right-1 -top-1 h-2 w-2 rounded-full bg-indigo-500" />
                    <span className="sr-only"> {t('agentMockup.fresh')}</span>
                  </>
                )}
              </button>
            )}
            {panelButtons.design && (
              <button type="button" onClick={() => panelButtons.onOpen('design')} className={PANEL_BUTTON}>
                {t('agentDocuments.design')}
              </button>
            )}
            {panelButtons.plan && (
              <button type="button" onClick={() => panelButtons.onOpen('plan')} className={PANEL_BUTTON}>
                {t('agentDocuments.plan')}
              </button>
            )}
            <button type="button" onClick={() => panelButtons.onOpen('changes')} className={PANEL_BUTTON}>
              {t('agentChanges.label')}
              {(panelButtons.added > 0 || panelButtons.removed > 0) && ' '}
              <ChangeCounts added={panelButtons.added} removed={panelButtons.removed} />
            </button>
            {panelButtons.showJobs && (
              <button type="button" onClick={() => panelButtons.onOpen('jobs')} className={PANEL_BUTTON}>
                {t('agentJobs.label')}
                {panelButtons.jobs > 0 && (
                  <>
                    <span aria-hidden> {panelButtons.jobs}</span>
                    <span className="sr-only"> {t('agentJobs.live', { count: panelButtons.jobs })}</span>
                  </>
                )}
              </button>
            )}
          </div>
        )}
      </div>
      {/* The region stays for aria-controls; its body renders only while open, so a closed one fetches no images. */}
      <div id={regionId} hidden={!descriptionOpen} className="mt-2 max-h-[33dvh] overflow-y-auto">
        {!descriptionOpen ? null : isLoading ? (
          <Spinner />
        ) : error ? (
          <p className={`text-sm ${ERROR_TEXT}`}>
            {getLocalizedError(error, t, 'agentWorkspace.itemLoadFailed')}
          </p>
        ) : !data?.description ? (
          <p className={`text-sm ${MUTED}`}>{t('agentWorkspace.noDescription')}</p>
        ) : (
          <div className="prose prose-sm dark:prose-invert max-w-none text-gray-700 dark:text-gray-300 break-words">
            <Markdown remarkPlugins={[remarkGfm]} components={markdownComponents}>
              {data.description}
            </Markdown>
          </div>
        )}
      </div>
    </header>
  )
}
