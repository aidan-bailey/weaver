import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { X } from 'lucide-react'
import type { StripTab } from '@/utils/assistantTabs'

interface AssistantTabsProps {
  tabs: StripTab[]
  onSelect: (tab: StripTab) => void
  onClose: (tab: StripTab) => void
}

const MARKER_CLASS: Record<NonNullable<StripTab['marker']>, string> = {
  approval: 'bg-amber-500',
  busy: 'animate-pulse bg-indigo-500',
  unread: 'bg-indigo-500',
}

const MARKER_LABEL = {
  approval: 'assistant.tabs.awaitingApproval',
  busy: 'assistant.tabs.working',
  unread: 'assistant.tabs.unread',
} as const

function tabStyle(tab: StripTab): string {
  if (tab.kind === 'draft') {
    return `italic text-gray-500 dark:text-gray-400 ${tab.active ? 'bg-gray-100 dark:bg-gray-800' : ''}`
  }
  return tab.active
    ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300'
    : 'text-gray-600 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800'
}

/** The assistant's chat tabs: General, one per work item, and the draft for the page's item. */
export function AssistantTabs({ tabs, onSelect, onClose }: AssistantTabsProps): ReactElement {
  const { t } = useTranslation()
  return (
    <div
      role="tablist"
      aria-label={t('assistant.tabs.label')}
      className="flex items-center gap-1 overflow-x-auto border-b border-gray-200 px-2 py-1 dark:border-gray-700"
    >
      {tabs.map((tab) => (
        // The tooltip is fixed, not absolute: the strip scrolls, and a
        // scroll container would clip an absolutely positioned one. With no
        // offsets it sits at its static position, the tab's top-left corner
        // (self-start), pushed below the tab by its margin.
        <div key={tab.key} className="group/tab relative flex shrink-0 items-center">
          <button
            type="button"
            role="tab"
            aria-selected={tab.active}
            onClick={() => onSelect(tab)}
            data-testid="assistant-tab"
            data-tab-key={tab.key}
            className={`flex items-center gap-1.5 whitespace-nowrap rounded-md py-1 pl-2 text-xs font-medium ${tab.closable ? 'pr-6' : 'pr-2'} ${tabStyle(tab)}`}
          >
            {tab.label}
            {tab.marker && (
              <>
                <span className={`h-2 w-2 shrink-0 rounded-full ${MARKER_CLASS[tab.marker]}`} aria-hidden />
                <span className="sr-only">{t(MARKER_LABEL[tab.marker])}</span>
              </>
            )}
          </button>
          {tab.closable && (
            <button
              type="button"
              onClick={() => onClose(tab)}
              aria-label={t('assistant.tabs.close')}
              className={`absolute right-1 rounded p-0.5 text-gray-500 hover:bg-gray-200 focus:opacity-100 group-hover/tab:opacity-100 dark:text-gray-400 dark:hover:bg-gray-700 ${tab.active ? 'opacity-100' : 'opacity-0'}`}
            >
              <X className="h-3 w-3" />
            </button>
          )}
          {tab.title && (
            <span className="pointer-events-none fixed z-50 mt-8 max-w-64 self-start truncate rounded bg-gray-900 px-2 py-1 text-xs whitespace-nowrap text-white opacity-0 transition-opacity group-hover/tab:opacity-100 dark:bg-gray-700">
              {tab.title}
            </span>
          )}
        </div>
      ))}
    </div>
  )
}
