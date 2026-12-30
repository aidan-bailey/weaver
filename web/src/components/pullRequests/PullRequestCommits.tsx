import { useTranslation } from 'react-i18next'
import { Spinner } from '@/components/ui/Spinner'
import { ERROR_TEXT, MUTED } from '@/components/ui/styles'
import { PullRequestTime } from '@/components/pullRequests/PullRequestBits'
import { getLocalizedError } from '@/utils/apiError'
import { shortHash, type CompareView } from '@/utils/pullRequests'

/** The compare's commits, newest as the API orders them. The compare's observer lives on the page, so an error shows here without a remount. */
export function PullRequestCommits({ view }: { view: CompareView }) {
  const { t } = useTranslation()
  switch (view.kind) {
    case 'loading':
      return <Spinner />
    case 'unavailable':
      return <p className={`text-sm ${MUTED}`}>{t('pullRequests.commits.unavailable')}</p>
    case 'failed':
      return (
        <p role="alert" className={`text-sm ${ERROR_TEXT}`}>
          {getLocalizedError(view.error, t, 'pullRequests.compareFailed')}
        </p>
      )
    case 'ready': {
      const { commits, commits_truncated } = view.compare
      if (commits.length === 0) return <p className={`text-sm ${MUTED}`}>{t('pullRequests.commits.empty')}</p>
      return (
        <div className="space-y-3">
          <ul className="divide-y divide-gray-200 rounded-lg border border-gray-200 bg-white dark:divide-gray-700 dark:border-gray-700 dark:bg-gray-800">
            {commits.map((c) => (
              <li key={c.hash} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2 text-sm">
                <span className="min-w-0 basis-full break-words font-medium text-gray-900 dark:text-gray-100 sm:flex-1 sm:truncate">{c.subject}</span>
                <span className={`truncate text-xs ${MUTED}`}>{c.author}</span>
                <span className={`text-xs ${MUTED}`}>
                  <PullRequestTime iso={c.authored_at} />
                </span>
                <code className="font-mono text-xs text-gray-600 dark:text-gray-300">{shortHash(c.hash)}</code>
              </li>
            ))}
          </ul>
          {commits_truncated && (
            <p className={`text-xs ${MUTED}`}>{t('pullRequests.commits.truncated', { count: commits.length })}</p>
          )}
        </div>
      )
    }
  }
}
