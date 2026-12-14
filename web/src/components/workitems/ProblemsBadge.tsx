import { AlertTriangle } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Tooltip } from '@/components/ui/Tooltip'

interface ProblemsBadgeProps {
  count?: number
  className?: string
}

/**
 * A mark for an item with open possible-problem findings, showing how many;
 * nothing for none. The count is the item's `open_findings_count`, which is
 * zero while item checks is off.
 */
export function ProblemsBadge({ count, className = '' }: ProblemsBadgeProps) {
  const { t } = useTranslation()
  if (!count || count <= 0) return null

  const label = t('workitems.problems.tooltip', { count })
  return (
    <Tooltip content={label} className="relative inline-flex shrink-0">
      <span
        data-testid="problems-badge"
        role="img"
        aria-label={label}
        className={`inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 text-xs font-medium bg-amber-100 dark:bg-amber-900/40 text-amber-700 dark:text-amber-300 shrink-0 ${className}`}
      >
        <AlertTriangle className="h-3 w-3 text-amber-600 dark:text-amber-400" aria-hidden="true" />
        {count}
      </span>
    </Tooltip>
  )
}
