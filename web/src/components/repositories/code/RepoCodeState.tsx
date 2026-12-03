import type { ReactNode } from 'react'
import { Link, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { MirrorStatusBadge } from '@/components/repositories/MirrorStatusBadge'
import type { RepoMirror } from '@/api/repositories'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { getErrorKey, getLocalizedError } from '@/utils/apiError'
import { formatFileSize } from '@/utils/fileSize'

const LINK_CLASS = 'text-sm font-medium text-indigo-600 hover:text-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300'

function Panel({ children }: { children: ReactNode }) {
  return (
    <div
      role="status"
      className="flex flex-col items-center gap-3 border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-8 text-center text-sm text-gray-600 dark:text-gray-300"
    >
      {children}
    </div>
  )
}

/** The wait for a mirror's first sync; `message` is the API's own words, shown when the caller has no mirror to badge. */
function Mirroring({ mirror, message }: { mirror?: RepoMirror; message?: string }) {
  const { t } = useTranslation()
  if (!mirror) return <Panel><p>{message}</p></Panel>
  return (
    <Panel>
      <Spinner />
      <p>{t('repositories.code.mirroring')}</p>
      <MirrorStatusBadge mirror={mirror} />
    </Panel>
  )
}

/** Explains why a repository's code can't be shown: a failed request, or a mirror that isn't readable yet. */
export function RepoCodeState({
  error,
  mirror,
  rootHref,
  defaultHref,
  fileSize,
  onRetry,
}: {
  error?: unknown
  mirror?: RepoMirror
  rootHref?: string
  defaultHref?: string
  /** The size in bytes of the file a `file_too_large` error is about, when known. */
  fileSize?: number
  onRetry?: () => void
}) {
  const { t } = useTranslation()
  const { projectKey } = useParams<{ projectKey: string }>()
  const { p } = useNamespacePath()
  const listHref = p(`/projects/${projectKey}/repositories`)

  const notFound = (
    <Panel>
      <p>{t('repositories.code.notFound')}</p>
      <Link to={listHref} className={LINK_CLASS}>{t('repositories.code.backToList')}</Link>
    </Panel>
  )

  if (error) {
    const key = getErrorKey(error)
    const status = isAxiosError(error) ? error.response?.status : undefined
    const message = getLocalizedError(error, t, 'repositories.code.loadFailed')
    switch (key) {
      case undefined:
        return status === 404 ? notFound : <Panel><p>{message}</p></Panel>
      case 'mirror_busy':
        return (
          <Panel>
            <p>{message}</p>
            {onRetry && <Button size="sm" variant="secondary" onClick={onRetry}>{t('repositories.code.retry')}</Button>}
          </Panel>
        )
      case 'ref_not_found':
        return (
          <Panel>
            <p>{message}</p>
            {defaultHref && <Link to={defaultHref} className={LINK_CLASS}>{t('repositories.code.toDefaultBranch')}</Link>}
          </Panel>
        )
      case 'file_too_large':
        return (
          <Panel>
            <p>{fileSize === undefined ? message : t('repositories.code.tooLargeSize', { size: formatFileSize(fileSize) })}</p>
          </Panel>
        )
      case 'mirror_not_ready':
        // The mirror is between its first clone and its first sync: the same wait as a pending mirror.
        return <Mirroring mirror={mirror} message={message} />
      case 'path_not_found':
        return (
          <Panel>
            <p>{message}</p>
            {rootHref && <Link to={rootHref} className={LINK_CLASS}>{t('repositories.code.toRoot')}</Link>}
          </Panel>
        )
      default:
        // repo_not_mirrored, mirror_unavailable and any other keyed error.
        return <Panel><p>{message}</p></Panel>
    }
  }

  if (mirror) {
    switch (mirror.status) {
      case 'none':
        return <Panel><p>{t('repositories.code.notMirrored')}</p></Panel>
      case 'pending':
      case 'syncing':
        return <Mirroring mirror={mirror} />
      case 'error':
        return <Panel><MirrorStatusBadge mirror={mirror} /></Panel>
    }
  }

  return notFound
}
