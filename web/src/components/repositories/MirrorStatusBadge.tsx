import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/Badge'
import { Tooltip } from '@/components/ui/Tooltip'
import type { RepoMirror, RepoMirrorStatus } from '@/api/repositories'
import { mirrorErrorI18nKey } from '@/utils/sourceRepo'
import { formatFileSize } from '@/utils/fileSize'

const STATUS_COLORS: Record<Exclude<RepoMirrorStatus, 'none'>, 'yellow' | 'blue' | 'green' | 'red'> = {
  pending: 'yellow',
  syncing: 'blue',
  ok: 'green',
  error: 'red',
}

/** The state of Weaver's copy of a repository; renders nothing when it is not mirrored. */
export function MirrorStatusBadge({ mirror }: { mirror: RepoMirror }) {
  const { t } = useTranslation()
  if (mirror.status === 'none') return null
  const errorKey = mirrorErrorI18nKey(mirror)
  const synced = mirror.last_synced_at ? new Date(mirror.last_synced_at).toLocaleString() : null
  const details = mirror.head_sha
    ? t('repositories.mirror.details', {
        branch: mirror.default_branch ?? '',
        sha: mirror.head_sha.slice(0, 7),
        count: mirror.branch_count ?? 0,
        size: formatFileSize(mirror.size_bytes ?? 0),
      })
    : undefined
  return (
    <Tooltip content={details} maxWidth={320}>
      <span className="inline-flex flex-wrap items-center gap-1.5">
        <Badge color={STATUS_COLORS[mirror.status]}>{t(`repositories.mirror.${mirror.status}`)}</Badge>
        {mirror.status === 'ok' && synced && <span>{t('repositories.mirror.lastSynced', { time: synced })}</span>}
        {errorKey && <span className="text-red-600 dark:text-red-400">{t(errorKey)}</span>}
        {mirror.status === 'error' && synced && <span>{t('repositories.mirror.lastGood', { time: synced })}</span>}
      </span>
    </Tooltip>
  )
}
