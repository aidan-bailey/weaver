import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import type { CISummaryRepo } from '@/api/ciRuns'
import type { GlobalScope } from '@/api/global'
import { useRequestCISync } from '@/hooks/useCIRuns'
import { getLocalizedError } from '@/utils/apiError'
import { ciSyncLine } from '@/utils/ciRuns'
import { formatRelativeTime } from '@/utils/duration'
import { repoLabel } from '@/utils/githubIssues'

/**
 * When the scope's CI was last copied, which repositories' syncs failed, and a button to ask for a sync.
 * With `syncEnabled` false (an administrator turned CI sync off) it says so, and the button is disabled.
 */
export function CISyncLine({
  scope,
  repositories,
  syncEnabled,
}: {
  scope: GlobalScope
  repositories: CISummaryRepo[]
  syncEnabled: boolean
}) {
  const { t } = useTranslation()
  const sync = useRequestCISync(scope)
  const [requestError, setRequestError] = useState<string | null>(null)
  const line = ciSyncLine(repositories)
  const repos = repositories.map((r) => r.repository)

  async function requestSync() {
    setRequestError(null)
    try {
      await sync.mutateAsync()
    } catch (err) {
      setRequestError(getLocalizedError(err, t, 'ci.sync.requestFailed'))
    }
  }

  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm text-gray-500 dark:text-gray-400">
      {line.lastSyncedAt && <span>{t('ci.sync.synced', { time: formatRelativeTime(line.lastSyncedAt) })}</span>}
      {!syncEnabled && <span>{t('ci.sync.off')}</span>}
      {syncEnabled && line.syncing && <span>{t('ci.sync.inProgress')}</span>}
      <Button variant="secondary" size="sm" disabled={!syncEnabled || sync.isPending || line.syncing} onClick={requestSync}>
        {t('ci.sync.now')}
      </Button>
      {requestError && (
        <span role="alert" className="text-red-600 dark:text-red-400">
          {requestError}
        </span>
      )}
      {line.errors.map(({ repository, key }) => (
        <span key={repository.id} role="alert" className="basis-full text-red-600 dark:text-red-400">
          {t('ci.sync.repoError', {
            repo: repoLabel(repository, repos),
            error: key ? t(key, { defaultValue: t('ci.sync.failed') }) : t('ci.sync.failed'),
          })}
        </span>
      ))}
    </div>
  )
}
