import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { MultiSelect } from '@/components/ui/MultiSelect'
import { Spinner } from '@/components/ui/Spinner'
import { getLocalizedError } from '@/utils/apiError'
import type { Namespace } from '@/api/namespaces'

interface GlobalPageHeaderProps {
  title: string
  /** The scope heading from `useGlobalScope`: "All namespaces", or the namespace's name. */
  scopeLabel: string
  /** The namespace filter shows in `d` only. */
  isGlobal: boolean
  namespaces: Namespace[]
  selected: string[]
  onSelectedChange: (slugs: string[]) => void
  /** Controls after the filter, such as a status toggle. */
  children?: ReactNode
}

/**
 * Title, scope heading and namespace filter shared by the global Milestones, Repositories and Agents pages.
 * It stays in view below the top bar while the page scrolls, so render it as a direct child of the page's root.
 */
export function GlobalPageHeader({ title, scopeLabel, isGlobal, namespaces, selected, onSelectedChange, children }: GlobalPageHeaderProps) {
  const { t } = useTranslation()
  return (
    <div className="sticky-page-header bg-gray-50 dark:bg-gray-900 flex flex-wrap items-center gap-x-4 gap-y-2">
      <h1 className="text-lg font-semibold text-gray-900 dark:text-gray-100 shrink-0">
        {title}
        <span className="ml-2 text-sm font-normal text-gray-500 dark:text-gray-400">{scopeLabel}</span>
      </h1>
      <div className="flex flex-wrap items-center gap-2 flex-1 justify-end">
        {isGlobal && (
          <div className="w-44">
            <MultiSelect
              options={namespaces.map((ns) => ({ value: ns.slug, label: ns.display_name }))}
              selected={selected}
              onChange={onSelectedChange}
              placeholder={t('global.namespaceFilter')}
            />
          </div>
        )}
        {children}
      </div>
    </div>
  )
}

interface GlobalPageBodyProps {
  isLoading: boolean
  error: unknown
  /** i18n key shown when the error has no key of its own. */
  errorKey: string
  isEmpty: boolean
  /** Shown when `isEmpty`; defaults to "Nothing to show here yet." */
  emptyMessage?: string
  hasNextPage: boolean
  isFetchingNextPage: boolean
  onLoadMore: () => void
  children: ReactNode
}

/** Loading, error and empty states plus "Load more" around a global list. */
export function GlobalPageBody({
  isLoading,
  error,
  errorKey,
  isEmpty,
  emptyMessage,
  hasNextPage,
  isFetchingNextPage,
  onLoadMore,
  children,
}: GlobalPageBodyProps) {
  const { t } = useTranslation()
  if (isLoading) {
    return (
      <div className="flex justify-center py-12">
        <Spinner size="lg" />
      </div>
    )
  }
  if (error) {
    return (
      <p role="alert" className="text-sm text-red-600 dark:text-red-400">
        {getLocalizedError(error, t, errorKey)}
      </p>
    )
  }
  if (isEmpty) {
    return (
      <div className="border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-6 text-center">
        <p className="text-sm text-gray-500 dark:text-gray-400">{emptyMessage ?? t('global.empty')}</p>
      </div>
    )
  }
  return (
    <>
      {children}
      {hasNextPage && (
        <div className="flex justify-center pt-2">
          <Button variant="secondary" disabled={isFetchingNextPage} onClick={onLoadMore}>
            {t('common.loadMore')}
          </Button>
        </div>
      )}
    </>
  )
}
