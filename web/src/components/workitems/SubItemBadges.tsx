import { ListTree } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { ParentSummary, SubItemSummary } from '@/api/workitems'
import { Tooltip } from '@/components/ui/Tooltip'

interface ParentChipProps {
  parent?: ParentSummary | null
  isCompleted?: boolean
  className?: string
}

/** Compact chip showing a work item's direct parent display ID. */
export function ParentChip({ parent, isCompleted = false, className = '' }: ParentChipProps) {
  if (!parent) return null

  return (
    <Tooltip content={`${parent.display_id} · ${parent.title}`} className="relative inline-flex shrink-0">
      <span
        data-testid="parent-chip"
        className={`inline-flex items-center rounded px-1.5 py-0.5 text-xs font-mono bg-gray-100 dark:bg-gray-700 text-gray-500 dark:text-gray-400 shrink-0 ${isCompleted ? 'opacity-40' : ''} ${className}`}
      >
        {'\u21B3'} {parent.display_id}
      </span>
    </Tooltip>
  )
}

interface SubItemRollupProps {
  summary?: SubItemSummary | null
  isCompleted?: boolean
  className?: string
}

/** Compact rollup pill showing completed/total sub-items when total > 0. */
export function SubItemRollup({ summary, isCompleted = false, className = '' }: SubItemRollupProps) {
  const { t } = useTranslation()
  if (!summary || summary.total <= 0) return null

  return (
    <Tooltip
      content={t('relations.childrenProgress', {
        completed: summary.completed,
        total: summary.total,
      })}
      className="relative inline-flex shrink-0"
    >
      <span
        data-testid="sub-item-rollup"
        className={`inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 text-xs font-medium bg-gray-100 dark:bg-gray-700 text-gray-600 dark:text-gray-300 shrink-0 ${isCompleted ? 'opacity-40' : ''} ${className}`}
      >
        <ListTree className="h-3 w-3" aria-hidden="true" />
        {summary.completed}/{summary.total}
      </span>
    </Tooltip>
  )
}
