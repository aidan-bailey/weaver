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
  /** Below 20rem of the nearest `@container` the pill keeps only its icon; the tooltip has the numbers. */
  collapsible?: boolean
}

/**
 * Compact rollup pill showing completed/total sub-items when total > 0, plus
 * how many are blocked. Blocked children never change the progress numbers.
 */
export function SubItemRollup({ summary, isCompleted = false, className = '', collapsible = false }: SubItemRollupProps) {
  const { t } = useTranslation()
  if (!summary || summary.total <= 0) return null
  const blocked = summary.blocked ?? 0
  const progress = t('relations.childrenProgress', { completed: summary.completed, total: summary.total })

  return (
    <Tooltip
      content={blocked > 0 ? `${progress} · ${t('subItems.blockedCount', { count: blocked })}` : progress}
      className="relative inline-flex shrink-0"
    >
      <span
        data-testid="sub-item-rollup"
        className={`inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 text-xs font-medium bg-gray-100 dark:bg-gray-700 text-gray-600 dark:text-gray-300 shrink-0 ${isCompleted ? 'opacity-40' : ''} ${className}`}
      >
        <ListTree className="h-3 w-3" aria-hidden="true" />
        <span className={collapsible ? '@max-[20rem]:sr-only' : undefined}>
          {summary.completed}/{summary.total}
          {blocked > 0 && (
            <span data-testid="sub-item-rollup-blocked" className="text-red-600 dark:text-red-400">
              {' · '}
              {t('subItems.blockedCount', { count: blocked })}
            </span>
          )}
        </span>
      </span>
    </Tooltip>
  )
}
