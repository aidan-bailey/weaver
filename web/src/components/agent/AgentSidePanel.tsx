import { useId, useRef, type KeyboardEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { useQueryClient } from '@tanstack/react-query'
import { Maximize2, RotateCw, X } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Tooltip } from '@/components/ui/Tooltip'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { agentDiffQueryKey, diffSignal } from '@/utils/agentChanges'
import { agentJobLogQueryKey, shownJob } from '@/utils/agentJobs'
import { paneNamespace, type DockItem } from '@/utils/agentDock'
import { agentDocumentKindKey, documentsOfKind } from '@/utils/agentDocuments'
import { agentMockupQueryKey } from '@/utils/agentMockup'
import { landBlock, type LandState } from '@/utils/agentLand'
import { branchFacts, pushWaitsForTurn, type PushState } from '@/utils/agentPush'
import type { PanelFacts, PanelTab } from '@/utils/agentPanel'
import { AgentChanges } from './AgentChanges'
import { AgentDocumentBody } from './AgentDocument'
import { AgentJobs } from './AgentJobs'
import { AgentMockupBody } from './AgentMockup'
import { ChangeCounts } from '@/components/ui/ChangeCounts'
import { BORDER } from '@/components/ui/styles'

interface AgentSidePanelProps {
  item: DockItem
  facts: PanelFacts
  tabs: PanelTab[]
  /** The selected tab: one of `tabs`. */
  tab: PanelTab
  onSelectTab: (tab: PanelTab) => void
  /** True while the panel has the conversation's place: the widen button is then "Show chat". */
  widened: boolean
  onToggleWidened: () => void
  /** Beside the chat only: below xl there is no side column to hide. */
  onHide?: () => void
  /** The Changes tab's open files, held above the panel (see `AgentChanges`). */
  changesOpen: Set<string> | null
  onChangesOpenChange: (open: Set<string>) => void
  /** The Jobs tab's pick and the job shown last, held above the panel with the open files; `onJobShown` must be stable. */
  jobPick: number | null
  lastJob: number | null
  onJobPick: (id: number) => void
  onJobShown: (id: number) => void
  /** The item's land state and the action that lands it at the reviewed head (see `useAgentLand`). */
  land: LandState
  onLand: (head: string | null) => Promise<void>
  /** The item's push state and the action that pushes its branch (see `useAgentPush`). */
  push: PushState
  onPush: () => Promise<void>
  /** The item's title: the Changes tab's Open pull request dialog starts its title from it. */
  itemTitle: string
  className?: string
}

const ICON_BUTTON = 'rounded p-1 text-gray-500 hover:bg-gray-100 hover:text-gray-700 dark:text-gray-400 dark:hover:bg-gray-700 dark:hover:text-gray-200'

/** One strip button that is only an icon: named for screen readers, and with the repo's tooltip. */
function IconButton({ label, onClick, children }: { label: string; onClick: () => void; children: ReactNode }) {
  return (
    <Tooltip content={label} className="relative inline-flex shrink-0">
      <button type="button" onClick={onClick} aria-label={label} className={ICON_BUTTON}>
        {children}
      </button>
    </Tooltip>
  )
}

/**
 * The Agents workspace's side panel: a strip of tabs (Mockup while the session has one, Design and Plan while it
 * has a document of that kind, then Changes and Jobs), then reload, widen (or "Show chat") and, beside the chat,
 * hide, over the selected tab's body. Only the selected tab's body is mounted: the mockup's frame is never hidden,
 * the diff isn't read while the mockup shows, and each comes back from its query's cache. Mount it under a `key` of
 * the item. The Changes tab's open files are held above it, so they outlive the body's mounts.
 */
export function AgentSidePanel({ item, facts, tabs, tab, onSelectTab, widened, onToggleWidened, onHide, changesOpen, onChangesOpenChange, jobPick, lastJob, onJobPick, onJobShown, land, onLand, push, onPush, itemTitle, className }: AgentSidePanelProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { activeNamespace } = useNamespaceContext()
  const ns = paneNamespace(item.namespace, activeNamespace?.slug)
  const id = useId()
  const panelId = `${id}-panel`
  const tabId = (name: PanelTab) => `${id}-tab-${name}`
  const tabRefs = useRef<Partial<Record<PanelTab, HTMLButtonElement | null>>>({})

  const reload = () => {
    let queryKey: unknown[] | null = null
    if (tab === 'mockup') {
      queryKey = facts.mockup && agentMockupQueryKey(item.projectKey, item.itemNumber, facts.mockup.screen, facts.mockup.changed, ns)
    } else if (tab === 'design' || tab === 'plan') {
      // The kind's key is a prefix, so it reloads whichever document the body shows.
      void queryClient.refetchQueries({ queryKey: agentDocumentKindKey(item.projectKey, item.itemNumber, tab, ns), type: 'active' })
      return
    } else if (tab === 'changes') {
      queryKey = agentDiffQueryKey(item.projectKey, item.itemNumber, ns)
    } else if (tab === 'jobs') {
      const job = shownJob(facts.jobs, jobPick, facts.focus, lastJob)
      queryKey = job === null ? null : agentJobLogQueryKey(item.projectKey, item.itemNumber, job, ns)
    }
    if (queryKey) void queryClient.refetchQueries({ queryKey, exact: true })
  }

  const onTabKeyDown = (e: KeyboardEvent) => {
    const step = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0
    if (step === 0) return
    e.preventDefault()
    const to = tabs[(tabs.indexOf(tab) + step + tabs.length) % tabs.length]
    onSelectTab(to)
    tabRefs.current[to]?.focus()
  }

  const showCounts = facts.added > 0 || facts.removed > 0
  const reloadLabel =
    tab === 'mockup'
      ? t('agentMockup.reload')
      : tab === 'design' || tab === 'plan'
        ? t('agentDocuments.reload')
        : tab === 'changes'
          ? t('agentChanges.reload')
          : t('agentJobs.reload')

  return (
    <section aria-label={t('agentPanel.label')} className={className}>
      <div className={`mb-2 flex items-center gap-2 border-b pb-2 text-sm ${BORDER}`}>
        <div role="tablist" aria-label={t('agentPanel.label')} className="flex min-w-0 items-center gap-1">
          {tabs.map((name) => {
            const selected = name === tab
            return (
              <button
                key={name}
                ref={(el) => {
                  tabRefs.current[name] = el
                }}
                type="button"
                role="tab"
                id={tabId(name)}
                aria-selected={selected}
                aria-controls={panelId}
                tabIndex={selected ? 0 : -1}
                onClick={() => onSelectTab(name)}
                onKeyDown={onTabKeyDown}
                className={`relative shrink-0 rounded-md px-2 py-1 font-medium focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-500 ${
                  selected
                    ? 'bg-gray-100 text-gray-900 dark:bg-gray-700 dark:text-gray-100'
                    : 'text-gray-500 hover:bg-gray-50 hover:text-gray-700 dark:text-gray-400 dark:hover:bg-gray-800 dark:hover:text-gray-200'
                }`}
              >
                {name === 'mockup' ? (
                  <>
                    {t('agentMockup.label')}
                    {!selected && facts.mockup?.fresh && (
                      <>
                        <span aria-hidden className="absolute -right-0.5 -top-0.5 h-2 w-2 rounded-full bg-indigo-500" />
                        <span className="sr-only"> {t('agentMockup.fresh')}</span>
                      </>
                    )}
                  </>
                ) : name === 'design' || name === 'plan' ? (
                  t(name === 'design' ? 'agentDocuments.design' : 'agentDocuments.plan')
                ) : name === 'jobs' ? (
                  <>
                    {t('agentJobs.label')}
                    {facts.liveJobs > 0 && (
                      <>
                        <span aria-hidden> {facts.liveJobs}</span>
                        <span className="sr-only"> {t('agentJobs.live', { count: facts.liveJobs })}</span>
                      </>
                    )}
                  </>
                ) : name === 'changes' ? (
                  <>
                    {t('agentChanges.label')}
                    {showCounts && ' '}
                    <ChangeCounts added={facts.added} removed={facts.removed} />
                  </>
                ) : null}
              </button>
            )
          })}
        </div>
        <div className="ml-auto flex shrink-0 items-center gap-1">
          <IconButton label={reloadLabel} onClick={reload}>
            <RotateCw className="h-4 w-4" aria-hidden />
          </IconButton>
          {widened ? (
            <Button variant="secondary" size="sm" onClick={onToggleWidened} className="shrink-0">{t('agentMockup.showChat')}</Button>
          ) : (
            <IconButton label={t('agentPanel.widen')} onClick={onToggleWidened}>
              <Maximize2 className="h-4 w-4" aria-hidden />
            </IconButton>
          )}
          {onHide && (
            <IconButton label={t('agentPanel.hide')} onClick={onHide}>
              <X className="h-4 w-4" aria-hidden />
            </IconButton>
          )}
        </div>
      </div>
      <div role="tabpanel" id={panelId} aria-labelledby={tabId(tab)} className={`min-h-0 flex-1 ${tab === 'jobs' ? 'flex h-full flex-col' : ''}`}>
        {tab === 'mockup' && facts.mockup ? (
          <AgentMockupBody item={item} mockup={facts.mockup} />
        ) : (tab === 'design' || tab === 'plan') && documentsOfKind(facts.documents, tab).length > 0 ? (
          <AgentDocumentBody key={tab} item={item} documents={documentsOfKind(facts.documents, tab)} />
        ) : tab === 'changes' && facts.loom ? (
          <div className="h-full overflow-y-auto overscroll-contain">
            <AgentChanges item={item} signal={diffSignal(facts.loom)} open={changesOpen} onOpenChange={onChangesOpenChange} closing={facts.closing} land={land} onLand={onLand} working={pushWaitsForTurn(facts.loom)} landBlock={landBlock(facts.loom)} branch={facts.loom.branch} push={push} onPush={onPush} facts={branchFacts(facts.loom)} sessionId={facts.sessionId} pullRequest={facts.pullRequest} itemTitle={itemTitle} />
          </div>
        ) : tab === 'jobs' && facts.loom ? (
          <AgentJobs
            item={item}
            jobs={facts.jobs}
            focus={facts.focus}
            pick={jobPick}
            last={lastJob}
            onPick={onJobPick}
            onShown={onJobShown}
          />
        ) : null}
      </div>
    </section>
  )
}
