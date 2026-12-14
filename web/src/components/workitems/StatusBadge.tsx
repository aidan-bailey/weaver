import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/Badge'
import { Tooltip } from '@/components/ui/Tooltip'
import type { WorkflowStatus } from '@/api/workflows'
import { statusText } from '@/utils/workflowStatus'

const categoryColors = {
  todo: 'gray',
  in_progress: 'blue',
  done: 'green',
  cancelled: 'red',
} as const

interface StatusBadgeProps {
  status: string
  statuses?: WorkflowStatus[]
  /** The status's category, for a caller that has it but not the workflow's statuses; used when `statuses` lacks the status. */
  category?: string
  /** Whether the badge names itself ("Status") on hover; off where the badge can move under a resting pointer. */
  tooltip?: boolean
}

export function StatusBadge({ status, statuses, category: fallbackCategory, tooltip = true }: StatusBadgeProps) {
  const { t } = useTranslation()
  const ws = statuses?.find((s) => s.name === status)
  const category = ws?.category ?? fallbackCategory ?? 'todo'
  const color = categoryColors[category as keyof typeof categoryColors] ?? 'gray'
  const label = statusText(t, status, ws?.display_name)
  const badge = <Badge color={color}>{label}</Badge>
  return tooltip ? <Tooltip content={t('workitems.form.status')}>{badge}</Tooltip> : badge
}
