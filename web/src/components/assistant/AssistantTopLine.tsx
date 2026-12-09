import type { MouseEvent, ReactElement, Ref } from 'react'
import { useTranslation } from 'react-i18next'
import { ArrowUpRight, ChevronDown, Sparkles, X } from 'lucide-react'
import { useNavigationGuard } from '@/contexts/NavigationGuardContext'

interface AssistantTopLineProps {
  /** The item the panel shows, with its page's path; null on General. */
  shown: { displayId: string; title: string | null; path: string } | null
  listId: string
  listOpen: boolean
  onToggleList: () => void
  onClose: () => void
  /** The line's button, so the list can hand focus back when it closes. */
  buttonRef: Ref<HTMLButtonElement>
}

/** A click the browser should handle itself: another button, or a modifier (new tab, new window). */
function isModifiedClick(e: MouseEvent): boolean {
  return e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey
}

/**
 * The panel's first line: what it shows (the item's ID and title, or General), which opens the
 * list of chats and agents; ↗ to the item's page through the navigation guard; and close.
 */
export function AssistantTopLine({ shown, listId, listOpen, onToggleList, onClose, buttonRef }: AssistantTopLineProps): ReactElement {
  const { t } = useTranslation()
  const { guardedNavigate } = useNavigationGuard()
  return (
    <header className="flex items-center gap-1 border-b border-gray-200 px-2 py-1.5 dark:border-gray-700">
      <h2 className="min-w-0 flex-1">
        <button
          ref={buttonRef}
          type="button"
          onClick={onToggleList}
          aria-expanded={listOpen}
          aria-controls={listId}
          data-testid="assistant-top-line"
          className="flex w-full min-w-0 items-center gap-1.5 rounded-md px-2 py-1 text-left text-sm text-gray-900 hover:bg-gray-100 dark:text-gray-100 dark:hover:bg-gray-800"
        >
          <ChevronDown className={`h-4 w-4 shrink-0 text-gray-500 transition-transform dark:text-gray-400 ${listOpen ? 'rotate-180' : ''}`} aria-hidden />
          {shown ? (
            <>
              <span className="shrink-0 font-semibold">{shown.displayId}</span>{' '}
              {shown.title && <span className="min-w-0 truncate text-gray-700 dark:text-gray-300">{shown.title}</span>}
            </>
          ) : (
            <>
              <Sparkles className="h-4 w-4 shrink-0 text-indigo-600 dark:text-indigo-400" aria-hidden />
              <span className="truncate font-semibold">{t('assistant.list.general')}</span>
            </>
          )}
        </button>
      </h2>
      {shown && (
        <a
          href={shown.path}
          onClick={(e) => {
            if (isModifiedClick(e)) return
            e.preventDefault()
            guardedNavigate(shown.path)
          }}
          aria-label={t('assistant.openItem', { item: shown.displayId })}
          data-testid="assistant-open-item"
          className="shrink-0 rounded-md p-1 text-gray-500 hover:bg-gray-100 dark:text-gray-400 dark:hover:bg-gray-800"
        >
          <ArrowUpRight className="h-4 w-4" aria-hidden />
        </a>
      )}
      <button
        type="button"
        onClick={onClose}
        aria-label={t('assistant.close')}
        className="shrink-0 rounded-md p-1 text-gray-500 hover:bg-gray-100 dark:text-gray-400 dark:hover:bg-gray-800"
      >
        <X className="h-4 w-4" />
      </button>
    </header>
  )
}
