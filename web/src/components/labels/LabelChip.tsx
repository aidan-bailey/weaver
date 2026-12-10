import type { CSSProperties } from 'react'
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
  /**
   * Below 20rem of the nearest `@container`, shrinks to a solid colour dot of the label's colour, with a
   * neutral edge so a pale or dark dot shows on either theme's rows; the name stays for assistive
   * technology. Needs `truncate`, and no `onRemove`.
   */
  collapsible?: boolean
}

/** A label as a coloured pill: `<repository> · <name>` for a repository label, the name otherwise. */
export function LabelChip({ label, className = '', truncate = false, onRemove, collapsible = false }: LabelChipProps) {
  const { t } = useTranslation()
  const theme = useResolvedTheme()
  const colors = labelChipColors(label.color, theme)
  const repository = label.scope === 'repository' ? label.repository_name : undefined

  // The pill's colours are variables, so a container query can swap them for the solid dot's.
  const colorVars = collapsible
    ? ({ '--chip-bg': colors.background, '--chip-fg': colors.color, '--chip-border': colors.border, '--chip-dot': label.color } as CSSProperties)
    : { background: colors.background, color: colors.color, borderColor: colors.border }
  const pillColors = collapsible ? 'bg-(color:--chip-bg) text-(color:--chip-fg) border-(color:--chip-border)' : ''
  const dot = collapsible
    ? '@max-[20rem]:h-2.5 @max-[20rem]:w-2.5 @max-[20rem]:min-w-0 @max-[20rem]:gap-0 @max-[20rem]:p-0 @max-[20rem]:bg-(color:--chip-dot) @max-[20rem]:border-black/25 dark:@max-[20rem]:border-white/40'
    : ''

  return (
    <span
      className={`inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-xs font-medium whitespace-nowrap ${truncate ? 'min-w-[2.75rem] max-w-full' : ''} ${pillColors} ${dot} ${className}`}
      style={colorVars}
    >
      <span className={`${truncate ? 'min-w-0 truncate' : ''} ${collapsible ? '@max-[20rem]:sr-only' : ''}`}>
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
