import { useTranslation } from 'react-i18next'
import { Tooltip } from '@/components/ui/Tooltip'
import type { ItemLabel } from '@/api/labelTypes'
import { labelDisplayName, splitVisible } from '@/utils/labels'
import { LabelChip } from './LabelChip'

interface LabelChipsProps {
  labels: ItemLabel[]
  /** How many chips show before the rest fold into a `+N`. */
  maxVisible?: number
  className?: string
}

/** A row of label chips; chips past `maxVisible` fold into a `+N` whose tooltip names them. */
export function LabelChips({ labels, maxVisible = 3, className = '' }: LabelChipsProps) {
  const { t } = useTranslation()
  if (labels.length === 0) return null
  const { visible, hidden } = splitVisible(labels, maxVisible)

  return (
    <span className={`inline-flex flex-wrap items-center gap-1 ${className}`}>
      {visible.map((label) => (
        <LabelChip key={label.id} label={label} />
      ))}
      {hidden.length > 0 && (
        <Tooltip content={hidden.map(labelDisplayName).join(', ')} maxWidth={320}>
          <span className="rounded-full border border-gray-200 px-2 py-0.5 text-xs font-medium whitespace-nowrap text-gray-600 dark:border-gray-700 dark:text-gray-300">
            {t('labels.more', { count: hidden.length })}
          </span>
        </Tooltip>
      )}
    </span>
  )
}
