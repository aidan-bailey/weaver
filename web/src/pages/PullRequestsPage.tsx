import { useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { PullRequestList } from '@/components/pullRequests/PullRequestList'

/** The project's pull requests, every repository's. */
export function PullRequestsPage() {
  const { t } = useTranslation()
  const { projectKey = '' } = useParams<{ projectKey: string }>()
  return (
    <div className="space-y-4">
      <div className="sticky-page-header flex items-center gap-4">
        <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100 shrink-0">{t('pullRequests.title')}</h2>
      </div>
      <PullRequestList projectKey={projectKey} />
    </div>
  )
}
