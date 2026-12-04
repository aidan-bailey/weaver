import { useTranslation } from 'react-i18next'
import { ArrowRight } from 'lucide-react'
import { Badge } from '@/components/ui/Badge'
import type { WorkflowStatus } from '@/api/workflows'
import { CATEGORY_COLORS, statusLabel } from '@/utils/workflowStatus'

interface TransitionBadgesProps {
  from: string
  to: string
  statuses: readonly WorkflowStatus[]
}

export function TransitionBadges({ from, to, statuses }: TransitionBadgesProps) {
  const { t } = useTranslation()
  const badge = (name: string) => (
    <Badge color={CATEGORY_COLORS[statuses.find((s) => s.name === name)?.category ?? ''] ?? 'gray'}>
      {statusLabel(t, name, statuses)}
    </Badge>
  )
  return (
    <span className="inline-flex items-center gap-1.5">
      {badge(from)}
      <ArrowRight className="h-3.5 w-3.5 text-gray-400" aria-hidden="true" />
      {badge(to)}
    </span>
  )
}
