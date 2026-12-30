import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ExternalLink } from 'lucide-react'
import { MirrorStatusBadge } from '@/components/repositories/MirrorStatusBadge'
import type { SourceRepo } from '@/api/repositories'
import { CloneUrl } from '@/components/repositories/CloneUrl'
import { cloneUrlToShow, safeRepoHref } from '@/utils/sourceRepo'
import { codeGraphPath } from '@/utils/codeGraph'
import { memoriesPath } from '@/utils/memoryUrls'

const TAB_CLASS = 'px-2.5 py-1 text-sm font-medium rounded-md transition-colors'
const TAB_ACTIVE = 'bg-indigo-50 text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300'
const TAB_IDLE = 'text-gray-600 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800'

/**
 * The repository page's top bar: name, upstream link, mirror state and the commit being viewed.
 * With `base` (the repository's project-scoped path) it also links the Code, Memories and Pull requests pages,
 * and the Code graph page while the repository's switch is on, `active` marking the one shown.
 */
export function RepoHeader({
  repo,
  commit,
  active,
  base,
}: {
  repo: SourceRepo
  commit?: string
  active?: 'code' | 'memories' | 'pull-requests' | 'graph'
  base?: string
}) {
  const { t } = useTranslation()
  const cloneUrl = cloneUrlToShow(repo)
  const bar = (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 min-w-0">
      <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100 truncate">{repo.name}</h2>
      <a
        href={safeRepoHref(repo.url)}
        target="_blank"
        rel="noopener noreferrer"
        aria-label={t('repositories.code.openUpstream', { name: repo.name })}
        className="p-1 rounded-md text-gray-400 hover:text-gray-600 hover:bg-gray-100 dark:hover:text-gray-200 dark:hover:bg-gray-800 transition-colors"
      >
        <ExternalLink className="h-4 w-4" aria-hidden="true" />
      </a>
      {repo.mirror && (
        <span className="text-xs text-gray-500 dark:text-gray-400">
          <MirrorStatusBadge mirror={repo.mirror} />
        </span>
      )}
      {commit && <code className="font-mono text-xs text-gray-500 dark:text-gray-400">{commit.slice(0, 7)}</code>}
      {base !== undefined && (
        <nav aria-label={t('repositories.code.sections')} className="ms-auto flex flex-wrap items-center gap-1">
          <Link
            to={base}
            aria-current={active === 'code' ? 'page' : undefined}
            className={`${TAB_CLASS} ${active === 'code' ? TAB_ACTIVE : TAB_IDLE}`}
          >
            {t('repositories.code.code')}
          </Link>
          <Link
            to={memoriesPath(base, '')}
            aria-current={active === 'memories' ? 'page' : undefined}
            className={`${TAB_CLASS} ${active === 'memories' ? TAB_ACTIVE : TAB_IDLE}`}
          >
            {t('memories.title')}
          </Link>
          <Link
            to={`${base}/pull-requests`}
            aria-current={active === 'pull-requests' ? 'page' : undefined}
            className={`${TAB_CLASS} ${active === 'pull-requests' ? TAB_ACTIVE : TAB_IDLE}`}
          >
            {t('pullRequests.title')}
          </Link>
          {repo.code_graph && (
            <Link
              to={codeGraphPath(base)}
              aria-current={active === 'graph' ? 'page' : undefined}
              className={`${TAB_CLASS} ${active === 'graph' ? TAB_ACTIVE : TAB_IDLE}`}
            >
              {t('codeGraph.title')}
            </Link>
          )}
        </nav>
      )}
    </div>
  )
  if (!cloneUrl) return bar
  return (
    <div className="space-y-2 min-w-0">
      {bar}
      <CloneUrl url={cloneUrl} />
    </div>
  )
}
