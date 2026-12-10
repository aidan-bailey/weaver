import { X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useResolvedTheme } from '@/hooks/useResolvedTheme'
import type { ItemLabel } from '@/api/labelTypes'
import { labelChipColors, labelDisplayName } from '@/utils/labels'

interface LabelChipProps {
  label: Pick<ItemLabel, 'name' | 'color' | 'scope' | 'repository_name'>
  className?: string
  /** Lets the chip shrink and cut its text with an ellipsis, for a row that must stay one line. It never shrinks below a few letters: a chip with no text left is an unreadable dot. */
  truncate?: boolean
  /** Shows a remove button when given. */
  onRemove?: () => void
}

/** A label as a coloured pill: `<repository> · <name>` for a repository label, the name otherwise. */
export function LabelChip({ label, className = '', truncate = false, onRemove }: LabelChipProps) {
  const { t } = useTranslation()
  const theme = useResolvedTheme()
  const colors = labelChipColors(label.color, theme)
  const repository = label.scope === 'repository' ? label.repository_name : undefined

  return (
    <span
      className={`inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-xs font-medium whitespace-nowrap ${truncate ? 'min-w-[2.75rem] max-w-full' : ''} ${className}`}
      style={{ background: colors.background, color: colors.color, borderColor: colors.border }}
    >
      <span className={truncate ? 'min-w-0 truncate' : undefined}>
        {repository && (
          <>
            <span className="opacity-70">{repository}</span>
            {' · '}
          </>
        )}
        {label.name}
      </span>
      {onRemove && (
        <button
          type="button"
          onClick={onRemove}
          aria-label={t('labels.remove', { name: labelDisplayName(label) })}
          className="-mr-1 rounded-full p-0.5 opacity-70 hover:opacity-100"
        >
          <X className="h-3 w-3" />
        </button>
      )}
    </span>
  )
}
