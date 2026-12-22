import { Ban } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Tooltip } from '@/components/ui/Tooltip'
import { isBlocked, type BlockerSummary } from '@/utils/dependencies'

interface BlockedBadgeProps {
  summary?: BlockerSummary | null
  className?: string
  /** Below 20rem of the nearest `@container` the pill keeps only its icon; the word stays for assistive technology. */
  collapsible?: boolean
}

/**
 * A "Blocked" pill for an item with open blockers; nothing otherwise. The
 * count includes blockers the viewer can't open, whose names never reach the
 * client.
 */
export function BlockedBadge({ summary, className = '', collapsible = false }: BlockedBadgeProps) {
  const { t } = useTranslation()
  if (!summary || !isBlocked({ blocker_summary: summary })) return null

  return (
    <Tooltip content={t('workitems.blocked.tooltip', { count: summary.open })} className="relative inline-flex shrink-0">
      <span
        data-testid="blocked-badge"
        className={`inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 text-xs font-medium bg-red-100 dark:bg-red-900/40 text-red-700 dark:text-red-300 shrink-0 ${className}`}
      >
        <Ban className="h-3 w-3" aria-hidden="true" />
        <span className={collapsible ? '@max-[20rem]:sr-only' : undefined}>{t('workitems.blocked.badge')}</span>
      </span>
    </Tooltip>
  )
}
