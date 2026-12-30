import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { FolderGit2, GitBranch, Lock } from 'lucide-react'
import { Badge } from '@/components/ui/Badge'
import { SyncStatusBadge } from '@/components/repositories/SyncStatusBadge'
import { MirrorStatusBadge } from '@/components/repositories/MirrorStatusBadge'
import type { SourceRepo } from '@/api/repositories'
import { CloneUrl } from '@/components/repositories/CloneUrl'
import { cloneUrlToShow, repoHost, safeRepoHref } from '@/utils/sourceRepo'

const NAME_CLASS =
  'truncate text-sm font-medium text-gray-900 dark:text-gray-100 hover:text-indigo-600 dark:hover:text-indigo-400'

interface RepositorySummaryProps {
  repo: SourceRepo
  /** Show the sync status line (catalog managers only). */
  showSync?: boolean
  /** Extra inline content after the metadata, e.g. a "not assigned" hint. */
  extra?: ReactNode
  /** An in-app destination for the name; when set, the name links there instead of to the upstream repository. */
  to?: string
}

export function RepositorySummary({ repo, showSync = false, extra, to }: RepositorySummaryProps) {
  const { t } = useTranslation()
  const cloneUrl = cloneUrlToShow(repo)
  return (
    <div className="w-full min-w-0 flex-1 space-y-1">
      <div className="flex items-center gap-2 min-w-0">
        <FolderGit2 className="w-4 h-4 shrink-0 text-gray-400" aria-hidden="true" />
        {to ? (
          <Link to={to} className={NAME_CLASS}>
            {repo.name}
          </Link>
        ) : (
          <a href={safeRepoHref(repo.url)} target="_blank" rel="noopener noreferrer" className={NAME_CLASS}>
            {repo.name}
          </a>
        )}
        {repo.visibility && (
          <Badge color={repo.visibility === 'public' ? 'green' : 'yellow'}>{t(`repositories.visibility.${repo.visibility}`)}</Badge>
        )}
        {repo.archived && <Badge color="gray">{t('repositories.archived')}</Badge>}
        {repo.has_token && <Lock className="w-3.5 h-3.5 shrink-0 text-gray-400" aria-label={t('repositories.hasToken')} />}
        {repo.auth === 'app' && <Badge color="indigo">{t('repositories.authApp')}</Badge>}
      </div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-gray-500 dark:text-gray-400">
        <span className="truncate">{repoHost(repo.url)}</span>
        {repo.default_branch && (
          <span className="inline-flex items-center gap-1">
            <GitBranch className="w-3 h-3" aria-hidden="true" />
            {repo.default_branch}
          </span>
        )}
        {repo.stars != null && <span>{t('repositories.stars', { n: repo.stars })}</span>}
        {repo.code_intelligence && <Badge color="indigo">{t('repositories.codeIntelligence')}</Badge>}
        {repo.code_graph && <Badge color="indigo">{t('repositories.codeGraph')}</Badge>}
        {showSync && <SyncStatusBadge repo={repo} />}
        {repo.mirror && <MirrorStatusBadge mirror={repo.mirror} />}
        {extra}
      </div>
      {cloneUrl && <CloneUrl url={cloneUrl} />}
      {repo.description && <p className="text-xs text-gray-500 dark:text-gray-400 line-clamp-2">{repo.description}</p>}
    </div>
  )
}
