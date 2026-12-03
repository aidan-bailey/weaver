import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { MapPin, Pin, X } from 'lucide-react'

interface ContextChipProps {
  label: string | null
  dropped: boolean
  onDrop: () => void
  /** The chat is bound to an item (`label` is its display ID): the chip stays and has no ×. */
  pinned?: boolean
}

const CHIP_CLASS = 'inline-flex max-w-full items-center gap-1 rounded-full bg-gray-100 py-0.5 pl-2 text-xs text-gray-700 dark:bg-gray-800 dark:text-gray-300'

/** What the next message will say the user is looking at; × leaves it out once. */
export function ContextChip({ label, dropped, onDrop, pinned = false }: ContextChipProps): ReactElement | null {
  const { t } = useTranslation()
  if (!label) return null
  if (pinned) {
    return (
      <div className={`${CHIP_CLASS} pr-2`} data-testid="assistant-context">
        <Pin className="h-3 w-3 shrink-0" aria-hidden />
        <span className="truncate">{t('assistant.context.pinned', { item: label })}</span>
      </div>
    )
  }
  if (dropped) return null
  return (
    <div className={`${CHIP_CLASS} pr-1`} data-testid="assistant-context">
      <MapPin className="h-3 w-3 shrink-0" aria-hidden />
      <span className="truncate">{label}</span>
      <button
        type="button"
        onClick={onDrop}
        aria-label={t('assistant.context.remove')}
        className="rounded-full p-0.5 hover:bg-gray-200 dark:hover:bg-gray-700"
      >
        <X className="h-3 w-3" />
      </button>
    </div>
  )
}
