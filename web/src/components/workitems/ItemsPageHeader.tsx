import { useRef, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { X, LayoutList, LayoutGrid, Network } from 'lucide-react'
import { useKeyboardShortcut } from '@/hooks/useKeyboardShortcut'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { useSearchPlaceholder } from '@/hooks/useSearchPlaceholder'

type ViewMode = 'list' | 'board' | 'graph'

function WorkItemSearchBar({ search, onSearchChange }: { search: string; onSearchChange: (v: string) => void }) {
  const { t } = useTranslation()
  const searchPlaceholder = useSearchPlaceholder(t('workitems.filters.search'))
  const searchRef = useRef<HTMLInputElement>(null)
  useKeyboardShortcut({ key: '/' }, () => searchRef.current?.focus())
  return (
    <div className="relative">
      <Input
        ref={searchRef}
        placeholder={searchPlaceholder}
        value={search}
        onChange={(e) => onSearchChange(e.target.value)}
        onKeyDown={(e) => { if (e.key === 'Escape') searchRef.current?.blur() }}
        className="pr-8"
      />
      {search && (
        <button
          onClick={() => { onSearchChange(''); searchRef.current?.focus() }}
          className="absolute right-2 top-1/2 -translate-y-1/2 p-0.5 rounded text-gray-400 hover:text-gray-600 dark:hover:text-gray-300"
          aria-label={t('common.clear')}
        >
          <X className="h-4 w-4" />
        </button>
      )}
    </div>
  )
}

interface ItemsPageHeaderProps {
  /** The heading's content; the page supplies its own text (and any responsive spans). */
  title: ReactNode
  headingLevel: 1 | 2
  /** With `onViewChange`, draws the list/board/graph toggle; a page that is one view leaves both unset. */
  viewMode?: ViewMode
  onViewChange?: (v: ViewMode) => void
  search: string
  onSearchChange: (q: string) => void
  /** Shows the New button when set. */
  onNew?: () => void
}

const activeToggle = 'bg-indigo-50 text-indigo-700 border-indigo-300 dark:bg-indigo-900/30 dark:text-indigo-300 dark:border-indigo-700'
const idleToggle = 'bg-white text-gray-700 border-gray-300 hover:bg-gray-50 dark:bg-gray-800 dark:text-gray-300 dark:border-gray-600 dark:hover:bg-gray-700'

/** The heading, list/board/graph toggle (when the page has one), search bar and New button above an items list. */
export function ItemsPageHeader({ title, headingLevel, viewMode, onViewChange, search, onSearchChange, onNew }: ItemsPageHeaderProps) {
  const { t } = useTranslation()
  const Heading = headingLevel === 1 ? 'h1' : 'h2'
  return (
    // The toggle's words show by the row's own width: beside the sidebar it is no wider at 640px than on a phone.
    <div className="sticky-page-header @container flex items-center gap-2 lg:gap-4">
      {/* The one part that gives way on a narrow screen: the toggle and the New button stay whole. */}
      <Heading className="min-w-0 truncate text-lg font-semibold text-gray-900 dark:text-gray-100">{title}</Heading>
      {viewMode && onViewChange && (
        <div className="grid grid-cols-3 rounded-md shadow-sm shrink-0">
          <button
            aria-pressed={viewMode === 'list'}
            className={`flex items-center justify-center gap-1.5 px-3 py-2 text-sm font-medium rounded-s-md border ${viewMode === 'list' ? activeToggle : idleToggle}`}
            onClick={() => onViewChange('list')}
          >
            <LayoutList className="h-4 w-4" />
            <span className="sr-only @min-[34rem]:not-sr-only">{t('workitems.view.list')}</span>
          </button>
          <button
            aria-pressed={viewMode === 'board'}
            className={`flex items-center justify-center gap-1.5 px-3 py-2 text-sm font-medium border-t border-e border-b ${viewMode === 'board' ? activeToggle : idleToggle}`}
            onClick={() => onViewChange('board')}
          >
            <LayoutGrid className="h-4 w-4" />
            <span className="sr-only @min-[34rem]:not-sr-only">{t('workitems.view.board')}</span>
          </button>
          <button
            aria-pressed={viewMode === 'graph'}
            className={`flex items-center justify-center gap-1.5 px-3 py-2 text-sm font-medium rounded-e-md border-t border-e border-b ${viewMode === 'graph' ? activeToggle : idleToggle}`}
            onClick={() => onViewChange('graph')}
          >
            <Network className="h-4 w-4" />
            <span className="sr-only @min-[34rem]:not-sr-only">{t('workitems.view.graph')}</span>
          </button>
        </div>
      )}
      <div className="flex items-center gap-2 flex-1 justify-end">
        <div className="hidden lg:block flex-1 min-w-0 max-w-lg">
          <WorkItemSearchBar search={search} onSearchChange={onSearchChange} />
        </div>
        {onNew && (
          <Button onClick={onNew} className="border border-transparent">
            <span className="lg:hidden">{t('workitems.newShort')}</span>
            <span className="hidden lg:inline">{t('workitems.new')}</span>
          </Button>
        )}
      </div>
    </div>
  )
}
