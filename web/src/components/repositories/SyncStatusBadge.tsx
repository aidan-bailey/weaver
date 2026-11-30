import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/Badge'
import type { RepoSyncStatus, SourceRepo } from '@/api/repositories'
import { syncErrorI18nKey } from '@/utils/sourceRepo'
import { showAppNotFoundHint } from '@/utils/githubApp'

const STATUS_COLORS: Record<RepoSyncStatus, 'yellow' | 'green' | 'red' | 'gray'> = {
  pending: 'yellow',
  ok: 'green',
  error: 'red',
  unsupported: 'gray',
}

export function SyncStatusBadge({ repo }: { repo: SourceRepo }) {
  const { t } = useTranslation()
  const errorKey = syncErrorI18nKey(repo)
  return (
    <span className="inline-flex flex-wrap items-center gap-1.5">
      <Badge color={STATUS_COLORS[repo.sync_status]}>{t(`repositories.sync.${repo.sync_status}`)}</Badge>
      {errorKey && <span className="text-red-600 dark:text-red-400">{t(errorKey)}</span>}
      {showAppNotFoundHint(repo) && (
        <span className="text-gray-500 dark:text-gray-400">{t('repositories.appNotFoundHint')}</span>
      )}
      {repo.sync_status === 'ok' && repo.last_synced_at && (
        <span>{t('repositories.lastSynced', { time: new Date(repo.last_synced_at).toLocaleString() })}</span>
      )}
    </span>
  )
}
