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

/**
 * The columns of every table of items. Each is as wide as its longest content in the nine languages (an ID of ten
 * characters, "10h 12m overdue"), which starts 0.75rem in, but for the longest statuses, which end in an ellipsis;
 * Title takes what is left, about 12rem at 1280px beside the sidebar. Priority and Complexity have the longest
 * headers beside their arrow: the first width holds all but Portuguese, which a wider table has room for. SLA and
 * Updated are in pixels, so that a larger font size setting takes less from Title; a table without Updated has room for
 * all of SLA's text at that size, which there ends at the table's edge.
 */
export const ITEM_COLUMN_CLASS = {
  /** After the checkbox column. */
  id: 'w-[6.1rem] lg:!ps-3',
  /** As the first column, which keeps the table's own padding. */
  idFirst: 'w-[6.8rem]',
  type: 'w-[5.75rem] lg:!ps-3',
  title: 'lg:!ps-3 lg:!pe-0',
  status: 'w-[7.25rem] lg:!ps-3',
  priority: 'w-[6.25rem] @min-[56rem]:w-[6.9rem] lg:!ps-3',
  complexity: 'w-[8rem] @min-[66rem]:w-[8.4rem] lg:!ps-3',
  sla: 'w-[145px] @max-[52rem]:w-[8.8rem] lg:!ps-3',
  updated: 'w-[112px] lg:!ps-3',
}

export interface WorkItemColumnOptions<T extends WorkItem> {
  /** Replaces the default mono display ID. */
  idBadge?: (row: T) => ReactNode
  /** Class of the ID column, for an `idBadge` of another width. */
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
    idBadge, idColumnClassName, statusesFor, isCompleted, hrefFor, onOpen,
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
      className: idColumnClassName ?? (selection ? ITEM_COLUMN_CLASS.id : ITEM_COLUMN_CLASS.idFirst),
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
      className: ITEM_COLUMN_CLASS.type,
      sortKey: 'type',
      render: (row) => <span className={isCompleted(row) ? 'opacity-40' : ''}><TypeBadge type={row.type} /></span>,
    },
    {
      key: 'title',
      header: t('workitems.table.title'),
      className: ITEM_COLUMN_CLASS.title,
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
            <SubItemRollup summary={row.sub_item_summary} isCompleted={done} collapsible />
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
      className: ITEM_COLUMN_CLASS.status,
      sortKey: 'status',
      render: (row) => <StatusBadge status={row.status} statuses={statusesFor(row)} inCell />,
    },
    {
      key: 'priority',
      header: t('workitems.table.priority'),
      className: ITEM_COLUMN_CLASS.priority,
      sortKey: 'priority',
      render: (row) => <span className={isCompleted(row) ? 'opacity-40' : ''}><PriorityBadge priority={row.priority} /></span>,
    },
    {
      key: 'complexity',
      header: t('workitems.table.complexity'),
      className: ITEM_COLUMN_CLASS.complexity,
      // Its header and badge need about 140px, which at 1280px with the sidebar open leaves Title a few characters.
      hiddenBelow: '2xl/59rem',
      sortKey: 'complexity',
      render: (row) => <span className={isCompleted(row) ? 'opacity-40' : ''}><ComplexityBadge complexity={row.complexity} variant="list" /></span>,
    },
  )

  if (assigneeLabel) {
    columns.push({
      key: 'assignee',
      header: t('global.items.assignee'),
      className: 'w-32',
      hiddenBelow: '2xl/70rem',
      render: (row) => <span className="text-gray-500 dark:text-gray-400">{assigneeLabel(row)}</span>,
    })
  }

  columns.push(
    {
      key: 'sla',
      header: t('sla.columnHeader'),
      className: ITEM_COLUMN_CLASS.sla,
      // At 1024px with the sidebar open, and at 1280px with the dock open too, the fixed columns would leave Title no
      // width at all; Updated the same, and it goes first where a large font size leaves room for one of the two.
      hiddenBelow: 'xl/46rem',
      sortKey: 'sla_target_at',
      render: (row) => <span className={isCompleted(row) ? 'opacity-40' : ''}><SLAIndicator sla={row.sla} short /></span>,
    },
    {
      key: 'updated',
      header: t('workitems.table.updated'),
      className: ITEM_COLUMN_CLASS.updated,
      hiddenBelow: 'xl/52rem',
      sortKey: 'updated_at',
      render: (row) => (
        <span className="text-gray-500 dark:text-gray-400">{new Date(row.updated_at).toLocaleDateString()}</span>
      ),
    },
  )

  return columns
}
