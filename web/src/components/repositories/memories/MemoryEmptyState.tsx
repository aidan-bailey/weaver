import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'

/**
 * The main pane when the repository has no live memory files. `newFileHref` is set only when the
 * viewer can write and the page can create a file.
 */
export function MemoryEmptyState({ newFileHref }: { newFileHref?: string }) {
  const { t } = useTranslation()
  return (
    <div
      role="status"
      className="flex flex-col items-center gap-3 border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-8 text-center text-sm text-gray-600 dark:text-gray-300"
    >
      <p className="font-medium text-gray-900 dark:text-gray-100">{t('memories.empty.title')}</p>
      <p>{t('memories.empty.body')}</p>
      {newFileHref && (
        <Link
          to={newFileHref}
          className="inline-flex items-center justify-center font-medium rounded-md px-2.5 py-1.5 text-xs bg-indigo-600 text-white hover:bg-indigo-700 focus:outline-none focus:ring-2 focus:ring-offset-2 focus:ring-indigo-500 dark:focus:ring-offset-gray-900"
        >
          {t('memories.newFile')}
        </Link>
      )}
    </div>
  )
}
