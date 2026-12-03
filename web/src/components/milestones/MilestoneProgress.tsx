import { useTranslation } from 'react-i18next'

interface MilestoneProgressProps {
  closed: number
  total: number
}

/** The closed/total count and progress bar of a milestone, as the project's Milestones page shows it. */
export function MilestoneProgress({ closed, total }: MilestoneProgressProps) {
  const { t } = useTranslation()
  const percent = total > 0 ? Math.round((closed / total) * 100) : 0
  return (
    <div>
      <div className="flex items-center justify-between text-sm text-gray-500 dark:text-gray-400 mb-1">
        <span>{total > 0 ? t('milestones.progress', { closed, total }) : t('milestones.progressNone')}</span>
        {total > 0 && <span>{percent}%</span>}
      </div>
      <div className="w-full bg-gray-200 dark:bg-gray-700 rounded-full h-3">
        <div className="bg-green-500 dark:bg-green-400 h-2 rounded-full transition-all" style={{ width: `${percent}%` }} />
      </div>
    </div>
  )
}

/** A milestone's due date: a countdown within a week or once overdue, else the date. */
export function MilestoneDueDate({ dueDate, isClosed }: { dueDate: string; isClosed: boolean }) {
  const { t } = useTranslation()
  const today = new Date()
  today.setHours(0, 0, 0, 0)
  const due = new Date(dueDate + 'T00:00:00')
  const diffDays = Math.round((due.getTime() - today.getTime()) / (1000 * 60 * 60 * 24))

  let text = dueDate
  let colorClass = 'text-gray-400 dark:text-gray-500'
  if (!isClosed) {
    if (diffDays < 0) {
      text = t('milestones.overdue', { days: Math.abs(diffDays) })
      colorClass = 'text-red-600 dark:text-red-400'
    } else if (diffDays === 0) {
      text = t('milestones.dueToday')
      colorClass = 'text-yellow-600 dark:text-yellow-400'
    } else if (diffDays <= 7) {
      text = t('milestones.dueIn', { days: diffDays })
      colorClass = 'text-yellow-600 dark:text-yellow-400'
    }
  }
  return <span className={`text-xs ${colorClass}`}>{text}</span>
}
