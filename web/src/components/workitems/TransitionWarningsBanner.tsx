import { useTranslation } from 'react-i18next'
import { X } from 'lucide-react'

interface TransitionWarningsBannerProps {
  messages: string[]
  onDismiss: () => void
}

/** An amber, dismissible box listing the transition actions that failed after a status change. Renders nothing for an empty list. */
export function TransitionWarningsBanner({ messages, onDismiss }: TransitionWarningsBannerProps) {
  const { t } = useTranslation()
  if (messages.length === 0) return null
  return (
    <div
      role="alert"
      className="mb-3 flex items-start justify-between gap-2 rounded-md border border-amber-200 dark:border-amber-800 bg-amber-50 dark:bg-amber-900/30 px-3 py-2 text-sm text-amber-800 dark:text-amber-200"
    >
      <div className="space-y-1">
        {messages.map((m, i) => (
          <p key={i}>{m}</p>
        ))}
      </div>
      <button
        type="button"
        onClick={onDismiss}
        aria-label={t('common.close')}
        className="text-amber-600 hover:text-amber-800 dark:text-amber-400 dark:hover:text-amber-200 shrink-0"
      >
        <X className="h-4 w-4" />
      </button>
    </div>
  )
}
