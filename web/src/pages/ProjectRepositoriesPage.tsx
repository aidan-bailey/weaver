import { useParams, Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ExternalLink, Settings } from 'lucide-react'
import { useProjectRepos } from '@/hooks/useRepositories'
import { useMembers } from '@/hooks/useProjects'
import { useAuth } from '@/contexts/AuthContext'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { Spinner } from '@/components/ui/Spinner'
import { RepositorySummary } from '@/components/repositories/RepositorySummary'
import { safeRepoHref } from '@/utils/sourceRepo'
import { getLocalizedError } from '@/utils/apiError'
import { codeGraphPath } from '@/utils/codeGraph'
import { memoriesPath } from '@/utils/memoryUrls'

const MANAGE_LINK_CLASS =
  'inline-flex items-center justify-center font-medium rounded-md px-2.5 py-1.5 text-xs bg-white text-gray-700 border border-gray-300 hover:bg-gray-50 focus:outline-none focus:ring-2 focus:ring-offset-2 focus:ring-indigo-500 dark:bg-gray-800 dark:text-gray-200 dark:border-gray-600 dark:hover:bg-gray-700 dark:focus:ring-offset-gray-900'

const PAGE_LINK_CLASS =
  'inline-flex items-center rounded-md px-2 py-1 text-xs font-medium text-indigo-600 hover:bg-gray-100 dark:text-indigo-400 dark:hover:bg-gray-800 transition-colors'

export function ProjectRepositoriesPage() {
  const { t } = useTranslation()
  const { projectKey } = useParams<{ projectKey: string }>()
  const { p } = useNamespacePath()
  const { user } = useAuth()
  const { data: members } = useMembers(projectKey ?? '')
  const { data: repos, isLoading, error } = useProjectRepos(projectKey ?? '')

  const currentUserMember = members?.find((m) => m.user_id === user?.id)
  const currentUserRole = currentUserMember?.role ?? (user?.global_role === 'admin' ? 'owner' : null)
  const canManage = currentUserRole === 'owner' || currentUserRole === 'admin' || user?.global_role === 'admin'
  const manageUrl = p(`/projects/${projectKey}/settings?tab=repositories`)

  if (isLoading) {
    return (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    )
  }

  return (
    <div className="max-w-3xl mx-auto space-y-6">
      <div className="sticky-page-header [--page-header-gap:1.5rem] flex items-center justify-between gap-4">
        <div>
          <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100">{t('repositories.title')}</h2>
          <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('repositories.pageDescription')}</p>
        </div>
        {canManage && (
          <Link to={manageUrl} className={`${MANAGE_LINK_CLASS} shrink-0`}>
            <Settings className="h-4 w-4 mr-1.5" aria-hidden="true" />
            {t('repositories.manage')}
          </Link>
        )}
      </div>

      {error ? (
        <p className="text-sm text-red-600 dark:text-red-400">
          {getLocalizedError(error, t, 'repositories.loadFailed')}
        </p>
      ) : (repos ?? []).length === 0 ? (
        <div className="border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-6 text-center">
          <p className="text-sm text-gray-500 dark:text-gray-400">{t('repositories.projectEmpty')}</p>
          {canManage && (
            <Link to={manageUrl} className={`${MANAGE_LINK_CLASS} mt-3`}>
              <Settings className="h-4 w-4 mr-1.5" aria-hidden="true" />
              {t('repositories.manage')}
            </Link>
          )}
        </div>
      ) : (
        <ul className="border border-gray-200 dark:border-gray-700 rounded-lg divide-y divide-gray-200 dark:divide-gray-700">
          {(repos ?? []).map((repo) => (
            <li key={repo.id} className="flex flex-col gap-2 p-4 sm:flex-row sm:items-start sm:justify-between sm:gap-3">
              <RepositorySummary repo={repo} to={p(`/projects/${projectKey}/repositories/${repo.id}`)} />
              <div className="flex items-center gap-2 shrink-0 self-end sm:self-auto">
                <Link
                  to={memoriesPath(p(`/projects/${projectKey}/repositories/${repo.id}`), '')}
                  className={PAGE_LINK_CLASS}
                >
                  {t('memories.title')}
                </Link>
                {repo.code_graph && (
                  <Link to={codeGraphPath(p(`/projects/${projectKey}/repositories/${repo.id}`))} className={PAGE_LINK_CLASS}>
                    {t('codeGraph.title')}
                  </Link>
                )}
                <a
                  href={safeRepoHref(repo.url)}
                  target="_blank"
                  rel="noopener noreferrer"
                  aria-label={t('repositories.openExternal', { name: repo.name })}
                  className="p-1.5 rounded-md text-gray-400 hover:text-gray-600 hover:bg-gray-100 dark:hover:text-gray-200 dark:hover:bg-gray-800 transition-colors"
                >
                  <ExternalLink className="h-4 w-4" aria-hidden="true" />
                </a>
              </div>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
