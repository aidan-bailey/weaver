import type { ReactNode } from 'react'
import { User, History } from 'lucide-react'
import { ScrollableRow } from '@/components/ui/ScrollableRow'
import { AgentAvatar, UserName } from '@/components/ui/UserName'
import type { MarkedUser } from '@/utils/userKind'
import { PriorityBadge } from '@/components/workitems/PriorityBadge'
import { ComplexityBadge } from '@/components/workitems/ComplexityBadge'
import { isComplexity } from '@/utils/complexity'
import { RepoTags } from '@/components/workitems/RepoTags'
import { LabelChips } from '@/components/labels/LabelChips'
import { ParentChip, SubItemRollup } from '@/components/workitems/SubItemBadges'
import { BlockedBadge } from '@/components/workitems/BlockedBadge'
import { ProblemsBadge } from '@/components/workitems/ProblemsBadge'
import { AgentIndicator } from '@/components/agent/AgentIndicator'
import type { AgentSession } from '@/api/agentSessions'
import { isBlocked } from '@/utils/dependencies'
import { TypeBadge } from '@/components/workitems/TypeBadge'
import { StatusBadge } from '@/components/workitems/StatusBadge'
import { InboxButton } from '@/components/workitems/InboxButton'
import { WatchButton } from '@/components/workitems/WatchButton'
import { SLAIndicator } from '@/components/SLAIndicator'
import { formatRelativeTime } from '@/utils/duration'
import { middleClickProps } from '@/utils/middleClick'
import { descriptionPreview } from '@/utils/workItemBoard'
import type { WorkItem } from '@/api/workitems'
import type { WorkflowStatus } from '@/api/workflows'

interface WorkItemMobileCardProps {
  item: WorkItem
  /** The item's namespace, when it is not the current one (the global pages). */
  namespaceSlug?: string
  /** Replaces the mono display ID (the global page: the namespace badge). */
  idBadge?: ReactNode
  statuses: WorkflowStatus[]
  showDates: boolean
  assigneeName: string
  /** The assignee, to mark an agent's; absent for nobody. */
  assignee?: MarkedUser
  inboxItemId?: string
  isWatching: boolean
  isCompleted?: boolean
  /** The item's agent session, shown as a status pill. */
  agentSession?: AgentSession
  onClick: () => void
  onMiddleClick?: () => void
}

export function WorkItemMobileCard({ item, namespaceSlug, idBadge, statuses, showDates, assigneeName, assignee, inboxItemId, isWatching, isCompleted = false, agentSession, onClick, onMiddleClick }: WorkItemMobileCardProps) {
  return (
    <div
      className="relative w-full text-start rounded-lg border border-gray-200 dark:border-gray-700 bg-white dark:bg-gray-800 p-3 shadow-sm hover:border-indigo-300 dark:hover:border-indigo-600 transition-colors cursor-pointer"
      onClick={onClick}
      {...middleClickProps(onMiddleClick)}
      role="button"
      tabIndex={0}
      onKeyDown={(e) => {
        if (e.key === 'Enter' || e.key === ' ') {
          e.preventDefault()
          onClick()
        }
      }}
    >
      <span className="absolute top-0 right-0 flex flex-col items-center" onClick={(e) => e.stopPropagation()}>
        <InboxButton workItemId={item.id} inboxItemId={inboxItemId} className="p-2" />
        <WatchButton projectKey={item.project_key} itemNumber={item.item_number} namespaceSlug={namespaceSlug} isWatching={isWatching} className="p-2" />
      </span>
      <ScrollableRow className="mr-5">
        {idBadge ? (
          // Never squeezed by the badges beside it: the row scrolls instead. A long namespace name truncates.
          <span className="inline-flex shrink-0 max-w-[14rem]">{idBadge}</span>
        ) : (
          <span className={`shrink-0 font-mono text-sm font-semibold ${isCompleted ? 'text-gray-400 dark:text-gray-500' : 'text-gray-700 dark:text-gray-300'}`}>{item.display_id}</span>
        )}
        <span className={`shrink-0 inline-flex ${isCompleted ? 'opacity-40' : ''}`}><TypeBadge type={item.type} /></span>
        <span className="shrink-0 inline-flex"><StatusBadge status={item.status} statuses={statuses} /></span>
        <span className={`shrink-0 inline-flex ${isCompleted ? 'opacity-40' : ''}`}><PriorityBadge priority={item.priority} /></span>
        {isComplexity(item.complexity) && (
          <span className={`shrink-0 inline-flex ${isCompleted ? 'opacity-40' : ''}`}><ComplexityBadge complexity={item.complexity} /></span>
        )}
        {!isCompleted && !showDates && item.sla && (
          <span className="shrink-0 inline-flex ml-auto"><SLAIndicator sla={item.sla} compact /></span>
        )}
      </ScrollableRow>
      {showDates && (
        <ScrollableRow className="mr-5 mt-1.5 text-xs text-gray-500 dark:text-gray-400" contentClassName="gap-3">
          <span className="shrink-0 inline-flex items-center gap-1">
            <AgentAvatar name={assigneeName} user={assignee} fallback={<User className="h-3 w-3" />} />
            <span className="truncate max-w-[8rem]"><UserName name={assigneeName} user={assignee} /></span>
          </span>
          <span className="shrink-0 inline-flex items-center gap-1">
            <History className="h-3 w-3" />
            {formatRelativeTime(item.updated_at)}
          </span>
          {!isCompleted && item.sla && <span className="shrink-0 inline-flex"><SLAIndicator sla={item.sla} /></span>}
        </ScrollableRow>
      )}
      {/* With no date line above it the title is beside the bell, so it ends before it as the first line does. */}
      <p className={`mt-1.5 text-sm font-medium truncate ${showDates ? '' : 'mr-5'} ${isCompleted ? 'line-through text-gray-400 dark:text-gray-500' : 'text-gray-900 dark:text-gray-100'}`}>{item.title}</p>
      {item.description && (
        <p className="mt-0.5 text-xs truncate text-gray-500 dark:text-gray-400">{descriptionPreview(item.description)}</p>
      )}
      {(agentSession || isBlocked(item) || (item.open_findings_count ?? 0) > 0 || item.parent || (item.sub_item_summary && item.sub_item_summary.total > 0) || (item.repositories && item.repositories.length > 0) || item.label_details.length > 0) && (
        <div className="mt-1.5 flex items-center gap-1 flex-wrap">
          <AgentIndicator session={agentSession} />
          <BlockedBadge summary={item.blocker_summary} />
          <ProblemsBadge count={item.open_findings_count} />
          <ParentChip parent={item.parent} isCompleted={isCompleted} namespaceSlug={namespaceSlug} />
          <SubItemRollup summary={item.sub_item_summary} isCompleted={isCompleted} />
          <RepoTags repositories={item.repositories} maxVisible={3} isCompleted={isCompleted} className="flex-wrap" />
          <LabelChips labels={item.label_details} maxVisible={3} isCompleted={isCompleted} />
        </div>
      )}
    </div>
  )
}
