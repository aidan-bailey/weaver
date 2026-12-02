import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { MapPin, X } from 'lucide-react'

interface ContextChipProps {
  label: string | null
  dropped: boolean
  onDrop: () => void
}

/** What the next message will say the user is looking at; × leaves it out once. */
export function ContextChip({ label, dropped, onDrop }: ContextChipProps): ReactElement | null {
  const { t } = useTranslation()
  if (!label || dropped) return null
  return (
    <div className="inline-flex max-w-full items-center gap-1 rounded-full bg-gray-100 py-0.5 pl-2 pr-1 text-xs text-gray-700 dark:bg-gray-800 dark:text-gray-300" data-testid="assistant-context">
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
