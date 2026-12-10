import { useTranslation } from 'react-i18next'
import { Tooltip } from '@/components/ui/Tooltip'
import type { ItemLabel } from '@/api/labelTypes'
import { labelDisplayName, splitVisible } from '@/utils/labels'
import { LabelChip } from './LabelChip'

interface LabelChipsProps {
  labels: ItemLabel[]
  /** How many chips show before the rest fold into a `+N`. */
  maxVisible?: number
  /** Keeps the row on one line: chips shrink and cut their text with an ellipsis (a tooltip gives the full name), and the `+N` stays whole. */
  nowrap?: boolean
  /** With `nowrap`: below 20rem of the nearest `@container` each chip becomes a colour dot, so a narrow cell keeps its width for the text beside the chips. */
  collapsible?: boolean
  /** Dims the chips, as `RepoTags` does for a completed item. */
  isCompleted?: boolean
  className?: string
}

/** A row of label chips; chips past `maxVisible` fold into a `+N` whose tooltip names them. */
export function LabelChips({ labels, maxVisible = 3, nowrap = false, collapsible = false, isCompleted = false, className = '' }: LabelChipsProps) {
  const { t } = useTranslation()
  if (labels.length === 0) return null
  const { visible, hidden } = splitVisible(labels, maxVisible)

  return (
    <span
      className={`inline-flex items-center gap-1 ${nowrap ? 'min-w-0 max-w-full flex-nowrap' : 'flex-wrap'} ${isCompleted ? 'opacity-40' : ''} ${className}`}
    >
      {visible.map((label) =>
        nowrap ? (
          <Tooltip key={label.id} content={labelDisplayName(label)} maxWidth={320} className={`relative inline-flex min-w-[2.75rem] shrink ${collapsible ? '@max-[20rem]:min-w-0' : ''}`}>
            <LabelChip label={label} truncate collapsible={collapsible} />
          </Tooltip>
        ) : (
          <LabelChip key={label.id} label={label} />
        ),
      )}
      {hidden.length > 0 && (
        <Tooltip content={hidden.map(labelDisplayName).join(', ')} maxWidth={320} className="relative inline-flex shrink-0">
          <span className={`rounded-full border border-gray-200 px-2 py-0.5 text-xs font-medium whitespace-nowrap text-gray-600 dark:border-gray-700 dark:text-gray-300 ${collapsible ? '@max-[20rem]:px-1' : ''}`}>
            {t('labels.more', { count: hidden.length })}
          </span>
        </Tooltip>
      )}
    </span>
  )
}
