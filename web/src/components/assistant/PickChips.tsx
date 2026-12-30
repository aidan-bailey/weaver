import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { X } from 'lucide-react'
import type { AssistantStoredPick } from '@/api/assistantTypes'
import { pickLabel, type HeldPick } from '@/utils/screenPicks'

interface PickChipsProps {
  /** The picks to draw, in click order: held ones above the message box, stored ones in the transcript. */
  picks: Array<HeldPick | AssistantStoredPick>
  /** Removes the pick at an index. Absent, the chips are read-only: the transcript's. */
  onRemove?: (index: number) => void
  /** Read-only chips on a waiting row, which has the page's background and not the bubble's. */
  waiting?: boolean
}

const HELD_CLASS = 'inline-flex max-w-full items-center gap-1 rounded-full bg-indigo-50 px-2 py-0.5 text-xs text-indigo-800 dark:bg-indigo-900/30 dark:text-indigo-200'
const WAITING_CLASS = 'inline-flex max-w-full items-center rounded-full bg-gray-100 px-2 py-0.5 text-xs text-gray-700 dark:bg-gray-800 dark:text-gray-200'
const SENT_CLASS = 'inline-flex max-w-full items-center rounded-full bg-white/20 px-2 py-0.5 text-xs'

/**
 * The picks a message carries: removable chips above the message box while they wait for the next send, and
 * read-only ones on the message once sent, in its waiting row and in the transcript.
 */
export function PickChips({ picks, onRemove, waiting = false }: PickChipsProps): ReactElement | null {
  const { t } = useTranslation()
  if (picks.length === 0) return null
  const [look, testId] = onRemove
    ? [HELD_CLASS, 'assistant-pick-chip']
    : waiting
      ? [WAITING_CLASS, 'waiting-row-pick']
      : [SENT_CLASS, 'assistant-user-pick']
  const screenName = (n: number) => t('assistant.screens.button', { number: n })
  return (
    <ul className="flex flex-wrap gap-1" aria-label={t('assistant.screens.picks')}>
      {picks.map((p, i) => {
        const label = pickLabel(p, screenName)
        return (
          // A pick is never reordered, and the same one may be held twice (not in a row), so the index keys it.
          <li key={i} className={look} data-testid={testId}>
            <span className="truncate" title={label}>
              {label}
            </span>
            {onRemove && (
              <button
                type="button"
                onClick={() => onRemove(i)}
                aria-label={t('assistant.screens.removePick', { label })}
                className="shrink-0 rounded-full p-0.5 hover:bg-indigo-100 dark:hover:bg-indigo-800/50"
              >
                <X className="h-3 w-3" aria-hidden />
              </button>
            )}
          </li>
        )
      })}
    </ul>
  )
}
