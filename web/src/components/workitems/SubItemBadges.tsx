import { ListTree } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import type { ParentSummary, SubItemSummary } from '@/api/workitems'
import { Tooltip } from '@/components/ui/Tooltip'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { itemPath } from '@/utils/globalView'

interface ParentChipProps {
  parent?: ParentSummary | null
  isCompleted?: boolean
  className?: string
  /** The parent's namespace, when it is not the active one (the global pages). Absent: the active namespace. */
  namespaceSlug?: string
}

/** Compact clickable chip linking to a work item's direct parent. */
export function ParentChip({ parent, isCompleted = false, className = '', namespaceSlug }: ParentChipProps) {
  const { p } = useNamespacePath()
  if (!parent) return null

  const parentPath = namespaceSlug
    ? itemPath(namespaceSlug, parent.project_key, parent.item_number)
    : p(`/projects/${parent.project_key}/items/${parent.item_number}`)

  return (
    <Tooltip content={`${parent.display_id}: ${parent.title}`} className="relative inline-flex shrink-0">
      <Link
        to={parentPath}
        data-testid="parent-chip"
        onClick={(e) => e.stopPropagation()}
        onMouseDown={(e) => e.stopPropagation()}
        onAuxClick={(e) => e.stopPropagation()}
        onKeyDown={(e) => {
          if (e.key === 'Enter') e.stopPropagation()
        }}
        className={`inline-flex items-center rounded px-1.5 py-0.5 text-xs font-mono bg-gray-100 dark:bg-gray-700 text-gray-500 dark:text-gray-400 hover:text-indigo-600 dark:hover:text-indigo-400 hover:underline shrink-0 transition-colors ${isCompleted ? 'opacity-40' : ''} ${className}`}
      >
        {'\u21B3'} {parent.display_id}
      </Link>
    </Tooltip>
  )
}

interface SubItemRollupProps {
  summary?: SubItemSummary | null
  isCompleted?: boolean
  className?: string
}

/**
 * Compact rollup pill showing completed/total sub-items when total > 0, plus
 * how many are blocked. Blocked children never change the progress numbers.
 */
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
        {(summary.blocked ?? 0) > 0 && (
          <span data-testid="sub-item-rollup-blocked" className="text-red-600 dark:text-red-400">
            {' · '}
            {t('subItems.blockedCount', { count: summary.blocked })}
          </span>
        )}
      </span>
    </Tooltip>
  )
}
