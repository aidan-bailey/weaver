import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { Column } from '@/components/ui/DataTable'
import { PriorityBadge } from '@/components/workitems/PriorityBadge'
import { ComplexityBadge } from '@/components/workitems/ComplexityBadge'
import { TypeBadge } from '@/components/workitems/TypeBadge'
import { StatusBadge } from '@/components/workitems/StatusBadge'
import { RepoTags } from '@/components/workitems/RepoTags'
import { LabelChips } from '@/components/labels/LabelChips'
import { ParentChip, SubItemRollup } from '@/components/workitems/SubItemBadges'
import { BlockedBadge } from '@/components/workitems/BlockedBadge'
import { ProblemsBadge } from '@/components/workitems/ProblemsBadge'
import { InboxButton } from '@/components/workitems/InboxButton'
import { WatchButton } from '@/components/workitems/WatchButton'
import { AgentIndicator } from '@/components/agent/AgentIndicator'
import { SLAIndicator } from '@/components/SLAIndicator'
import { Tooltip } from '@/components/ui/Tooltip'
import { isPlainLeftClick } from '@/utils/middleClick'
import { descriptionPreview } from '@/utils/workItemBoard'
import type { WorkItem } from '@/api/workitems'
import type { WorkflowStatus } from '@/api/workflows'
import type { AgentSession } from '@/api/agentSessions'

export interface WorkItemColumnOptions<T extends WorkItem> {
  /** Replaces the default mono display ID. */
  idBadge?: (row: T) => ReactNode
  /** Class of the ID column (default `w-[102px]`). */
  idColumnClassName?: string
  /** Workflow statuses that resolve the row's status badge. */
  statusesFor: (row: T) => WorkflowStatus[] | undefined
  /** True when the row shows as completed; already accounts for the strikethrough preference. */
  isCompleted: (row: T) => boolean
  /** The detail page URL; the title is a link to it. */
  hrefFor: (row: T) => string
  /** A plain left click on the title link. */
  onOpen: (row: T) => void
  agentSessions: ReadonlyMap<string, AgentSession>
  watchedIds: ReadonlySet<string>
  inboxByWorkItemId: ReadonlyMap<string, string>
  /** The row's namespace, for its watch toggle and parent chip (the global pages: `row.namespace_slug`). Absent: the active namespace. */
  namespaceOf?: (row: T) => string | undefined
  /** Adds the checkbox column. */
  selection?: { selected: ReadonlySet<number>; toggle: (itemNumber: number) => void }
  /** Adds the assignee column after priority. */
  assigneeLabel?: (row: T) => string
}

/** The items table's columns, shared by the project and global items pages. */
export function useWorkItemColumns<T extends WorkItem>(opts: WorkItemColumnOptions<T>): Column<T>[] {
  const { t } = useTranslation()
  const {
    idBadge, idColumnClassName = 'w-[102px]', statusesFor, isCompleted, hrefFor, onOpen,
    agentSessions, watchedIds, inboxByWorkItemId, namespaceOf, selection, assigneeLabel,
  } = opts

  const columns: Column<T>[] = []

  if (selection) {
    columns.push({
      key: 'select',
      header: '',
      className: 'w-10',
      resizable: false,
      render: (row) => (
        <input
          type="checkbox"
          checked={selection.selected.has(row.item_number)}
          onChange={(e) => { e.stopPropagation(); selection.toggle(row.item_number) }}
          onClick={(e) => e.stopPropagation()}
        />
      ),
    })
  }

  columns.push(
    {
      key: 'display_id',
      header: t('workitems.table.id'),
      className: idColumnClassName,
      sortKey: 'item_number',
      render: (row) => {
        if (idBadge) return idBadge(row)
        const done = isCompleted(row)
        return <span className={`font-mono ${done ? 'text-gray-400 dark:text-gray-500' : 'text-gray-500 dark:text-gray-400'}`}>{row.display_id}</span>
      },
    },
    {
      key: 'type',
      header: t('workitems.table.type'),
      className: 'w-20',
      sortKey: 'type',
      render: (row) => <span className={isCompleted(row) ? 'opacity-40' : ''}><TypeBadge type={row.type} /></span>,
    },
    {
      key: 'title',
      header: t('workitems.table.title'),
      className: 'lg:!pr-2',
      resizable: false,
      sortKey: 'title',
      render: (row) => {
        const done = isCompleted(row)
        const watching = watchedIds.has(row.id)
        const inboxItemId = inboxByWorkItemId.get(row.id)
        return (
          <div className="@container flex items-center gap-1 min-w-0">
            <Tooltip content={row.title} className="relative block min-w-0 flex-1">
              <span className={`truncate block ${!done && row.description ? 'text-gray-400 dark:text-gray-500' : ''}`}>
                <a
                  href={hrefFor(row)}
                  className={done ? 'line-through text-gray-400 dark:text-gray-500' : 'font-medium text-gray-900 dark:text-gray-100'}
                  onClick={(e) => {
                    e.stopPropagation()
                    if (isPlainLeftClick(e)) {
                      e.preventDefault()
                      onOpen(row)
                    }
                  }}
                >
                  {row.title}
                </a>
                {row.description && !done && (
                  <span className="font-normal text-xs"> – {descriptionPreview(row.description)}</span>
                )}
              </span>
            </Tooltip>
            <AgentIndicator session={agentSessions.get(row.id)} collapsible />
            <BlockedBadge summary={row.blocker_summary} collapsible />
            <ProblemsBadge count={row.open_findings_count} />
            {/* In a narrow cell only the chip's arrow has room; its tooltip names the parent. */}
            <ParentChip parent={row.parent} isCompleted={done} namespaceSlug={namespaceOf?.(row)} className="@max-[20rem]:w-5 @max-[20rem]:overflow-hidden" />
            <SubItemRollup summary={row.sub_item_summary} isCompleted={done} />
            <RepoTags repositories={row.repositories} maxVisible={2} isCompleted={done} className="shrink-0" collapsible />
            {row.label_details.length > 0 && (
              // Capped so chips never take all of the title's width: in a cell narrower than 20rem (the row is an `@container`) they collapse to colour dots, and wider they shrink and ellipsise inside the cap, down to a few letters each.
              <span className="flex min-w-0 max-w-[40%] shrink overflow-hidden">
                <LabelChips labels={row.label_details} maxVisible={2} nowrap collapsible isCompleted={done} />
              </span>
            )}
            <span className="shrink-0 ml-auto flex items-center gap-1" onClick={(e) => e.stopPropagation()}>
              <span className={`${watching ? 'opacity-100' : 'can-hover:opacity-0 group-hover:opacity-100 focus-within:opacity-100'} transition-opacity`}>
                <WatchButton projectKey={row.project_key} itemNumber={row.item_number} namespaceSlug={namespaceOf?.(row)} isWatching={watching} />
              </span>
              <span className={`${inboxItemId ? 'opacity-100' : 'can-hover:opacity-0 group-hover:opacity-100 focus-within:opacity-100'} transition-opacity`}>
                <InboxButton workItemId={row.id} inboxItemId={inboxItemId} />
              </span>
            </span>
          </div>
        )
      },
    },
    {
      key: 'status',
      header: t('workitems.table.status'),
      className: 'w-24 lg:!pl-3',
      sortKey: 'status',
      render: (row) => <StatusBadge status={row.status} statuses={statusesFor(row)} />,
    },
    {
      key: 'priority',
      header: t('workitems.table.priority'),
      className: 'w-28',
      sortKey: 'priority',
      render: (row) => <span className={isCompleted(row) ? 'opacity-40' : ''}><PriorityBadge priority={row.priority} /></span>,
    },
    {
      key: 'complexity',
      header: t('workitems.table.complexity'),
      className: 'w-32',
      // Its header and badge need about 140px, which at 1280px with the sidebar open leaves Title a few characters.
      hiddenBelow: '2xl',
      sortKey: 'complexity',
      render: (row) => <span className={isCompleted(row) ? 'opacity-40' : ''}><ComplexityBadge complexity={row.complexity} variant="list" /></span>,
    },
  )

  if (assigneeLabel) {
    columns.push({
      key: 'assignee',
      header: t('global.items.assignee'),
      className: 'w-32',
      hiddenBelow: '2xl',
      render: (row) => <span className="text-gray-500 dark:text-gray-400">{assigneeLabel(row)}</span>,
    })
  }

  columns.push(
    {
      key: 'sla',
      header: t('sla.columnHeader'),
      className: 'w-[110px]',
      // At 1024px with the sidebar open the fixed columns would leave Title no width at all; Updated the same.
      hiddenBelow: 'xl',
      sortKey: 'sla_target_at',
      render: (row) => <span className={isCompleted(row) ? 'opacity-40' : ''}><SLAIndicator sla={row.sla} /></span>,
    },
    {
      key: 'updated',
      header: t('workitems.table.updated'),
      className: 'w-[130px]',
      hiddenBelow: 'xl',
      sortKey: 'updated_at',
      render: (row) => (
        <span className="text-gray-500 dark:text-gray-400">{new Date(row.updated_at).toLocaleDateString()}</span>
      ),
    },
  )

  return columns
}
