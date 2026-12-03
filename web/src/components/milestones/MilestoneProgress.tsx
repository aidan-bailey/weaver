import { useTranslation } from 'react-i18next'
import { dueDateStatus, progressPercent } from '@/utils/milestoneProgress'

interface MilestoneProgressProps {
  closed: number
  total: number
  /** Height of the filled part; the Milestones page's card draws it shorter than the track. */
  fillHeight?: 'h-2' | 'h-3'
}

/** The closed/total count and progress bar of a milestone. */
export function MilestoneProgress({ closed, total, fillHeight = 'h-2' }: MilestoneProgressProps) {
  const { t } = useTranslation()
  const percent = progressPercent(closed, total)
  return (
    <div>
      <div className="flex items-center justify-between text-sm text-gray-500 dark:text-gray-400 mb-1">
        <span>{total > 0 ? t('milestones.progress', { closed, total }) : t('milestones.progressNone')}</span>
        {total > 0 && <span>{percent}%</span>}
      </div>
      <div className="w-full bg-gray-200 dark:bg-gray-700 rounded-full h-3">
        <div className={`bg-green-500 dark:bg-green-400 ${fillHeight} rounded-full transition-all`} style={{ width: `${percent}%` }} />
      </div>
    </div>
  )
}

const TONE_CLASS = {
  muted: 'text-gray-400 dark:text-gray-500',
  red: 'text-red-600 dark:text-red-400',
  yellow: 'text-yellow-600 dark:text-yellow-400',
} as const

const SIZE_CLASS = { xs: 'text-xs', sm: 'text-sm' } as const

/** A milestone's due date: a countdown within a week or once overdue, else the date. `size` is the text size each page uses. */
export function MilestoneDueDate({ dueDate, isClosed, size = 'xs' }: { dueDate: string; isClosed: boolean; size?: 'xs' | 'sm' }) {
  const { t } = useTranslation()
  const status = dueDateStatus(dueDate, isClosed)
  const text =
    status.kind === 'overdue'
      ? t('milestones.overdue', { days: status.days })
      : status.kind === 'dueToday'
        ? t('milestones.dueToday')
        : status.kind === 'dueIn'
          ? t('milestones.dueIn', { days: status.days })
          : dueDate
  return <span className={`${SIZE_CLASS[size]} ${TONE_CLASS[status.tone]}`}>{text}</span>
}
