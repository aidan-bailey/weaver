import { useTranslation } from 'react-i18next'
import { AlertTriangle } from 'lucide-react'

/** The generated MEMORY.md: read-only, with a note that Weaver derives it and a warning when Claude's view of it is cut. `indexSource` says whether memory facts had a part in the order, or only type and date. */
export function MemoryIndexPanel({ index, truncated, indexSource }: { index: string; truncated: boolean; indexSource: 'ranked' | 'frontmatter' }) {
  const { t } = useTranslation()
  return (
    <div className="space-y-3 min-w-0">
      <div>
        <h3 className="text-sm font-semibold text-gray-900 dark:text-gray-100 font-mono">MEMORY.md</h3>
        <p className="mt-1 text-xs text-gray-500 dark:text-gray-400">{t('memories.index.note')}</p>
        <p className="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {t(indexSource === 'ranked' ? 'memories.index.ranked' : 'memories.index.ordered')}
        </p>
      </div>
      {truncated && (
        <div
          role="alert"
          className="flex items-start gap-2 rounded-lg border border-amber-300 dark:border-amber-700 bg-amber-50 dark:bg-amber-900/20 p-3 text-sm text-amber-800 dark:text-amber-300"
        >
          <AlertTriangle className="h-4 w-4 mt-0.5 shrink-0" aria-hidden="true" />
          <p>{t('memories.index.truncated')}</p>
        </div>
      )}
      {index.trim() === '' ? (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('memories.index.empty')}</p>
      ) : (
        <pre className="text-xs font-mono whitespace-pre-wrap break-words rounded-lg border border-gray-200 dark:border-gray-700 bg-gray-50 dark:bg-gray-800/60 p-3 text-gray-800 dark:text-gray-200">
          {index}
        </pre>
      )}
    </div>
  )
}
