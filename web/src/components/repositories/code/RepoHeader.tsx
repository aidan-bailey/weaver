import { useTranslation } from 'react-i18next'
import { ExternalLink } from 'lucide-react'
import { MirrorStatusBadge } from '@/components/repositories/MirrorStatusBadge'
import type { SourceRepo } from '@/api/repositories'
import { safeRepoHref } from '@/utils/sourceRepo'

/** The repository page's top bar: name, upstream link, mirror state and the commit being viewed. */
export function RepoHeader({ repo, commit }: { repo: SourceRepo; commit?: string }) {
  const { t } = useTranslation()
  return (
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
    </div>
  )
}
