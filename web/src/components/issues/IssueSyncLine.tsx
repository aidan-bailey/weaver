import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import type { IssueSummaryRepo } from '@/api/githubIssues'
import { useRequestIssueSync } from '@/hooks/useGitHubIssues'
import { formatRelativeTime } from '@/utils/duration'
import { issueSyncLine, repoLabel } from '@/utils/githubIssues'
import { getLocalizedError } from '@/utils/apiError'

/**
 * When the project's issues were last copied, what is failing, and a button to ask for a sync.
 * With `syncEnabled` false (an administrator turned sync off) it says so in place of the syncing texts, and the button is disabled.
 */
export function IssueSyncLine({
  projectKey,
  repositories,
  syncEnabled,
}: {
  projectKey: string
  repositories: IssueSummaryRepo[]
  syncEnabled: boolean
}) {
  const { t } = useTranslation()
  const sync = useRequestIssueSync(projectKey)
  const [requestError, setRequestError] = useState<string | null>(null)
  const line = issueSyncLine(repositories)

  async function requestSync() {
    setRequestError(null)
    try {
      await sync.mutateAsync()
    } catch (err) {
      setRequestError(getLocalizedError(err, t, 'issues.sync.requestFailed'))
    }
  }

  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm text-gray-500 dark:text-gray-400">
      {line.lastSyncedAt && <span>{t('issues.sync.synced', { time: formatRelativeTime(line.lastSyncedAt) })}</span>}
      {!syncEnabled && <span>{t('issues.sync.off')}</span>}
      {syncEnabled && line.syncing && <span>{t('issues.sync.inProgress')}</span>}
      {syncEnabled && line.firstSync && <span>{t('issues.sync.firstSync')}</span>}
      {line.errors.map(({ repo, key }) => (
        <span key={repo.id} role="alert" className="text-red-600 dark:text-red-400">
          {t('issues.sync.repoError', { repo: repoLabel(repo, repositories), error: t(key) })}
        </span>
      ))}
      <Button variant="secondary" size="sm" disabled={!syncEnabled || sync.isPending || line.syncing} onClick={requestSync}>
        {t('issues.sync.now')}
      </Button>
      {requestError && (
        <span role="alert" className="text-red-600 dark:text-red-400">
          {requestError}
        </span>
      )}
    </div>
  )
}
