import { useMemo } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useGlobalRepositories } from '@/hooks/useGlobal'
import { useGlobalScope } from '@/hooks/useGlobalScope'
import { GlobalPageBody, GlobalPageHeader } from '@/components/GlobalPage'
import { NamespaceBadge } from '@/components/NamespaceBadge'
import { RepositorySummary } from '@/components/repositories/RepositorySummary'
import { projectPath } from '@/utils/globalView'

/** Read-only: repositories are managed in a namespace's or project's own settings. */
export function GlobalRepositoriesPage() {
  const { t } = useTranslation()
  const { isGlobal, scope, scopeLabel, selected, setSelected, namespaces } = useGlobalScope()

  const query = useGlobalRepositories(scope)
  const repos = useMemo(() => query.data?.pages.flatMap((page) => page.data) ?? [], [query.data])

  return (
    <div className="space-y-4 p-6">
      <GlobalPageHeader
        title={t('global.repositories.title')}
        scopeLabel={scopeLabel}
        isGlobal={isGlobal}
        namespaces={namespaces}
        selected={selected}
        onSelectedChange={setSelected}
      />

      <GlobalPageBody
        isLoading={query.isLoading}
        error={query.error}
        errorKey="global.repositories.loadError"
        isEmpty={repos.length === 0}
        emptyMessage={t('global.repositories.empty')}
        hasNextPage={query.hasNextPage}
        isFetchingNextPage={query.isFetchingNextPage}
        onLoadMore={() => void query.fetchNextPage()}
      >
        <ul className="border border-gray-200 dark:border-gray-700 rounded-lg divide-y divide-gray-200 dark:divide-gray-700">
          {repos.map((repo) => (
            <li key={repo.id} className="space-y-2 p-4">
              <NamespaceBadge slug={repo.namespace_slug} name={repo.namespace_name} icon={repo.namespace_icon} color={repo.namespace_color} />
              <RepositorySummary repo={repo} />
              {repo.projects.length > 0 && (
                <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-gray-500 dark:text-gray-400">
                  <span>{t('global.repositories.projects')}</span>
                  {repo.projects.map((project) => (
                    <Link
                      key={`${project.namespace_slug}/${project.project_key}`}
                      to={`${projectPath(project.namespace_slug, project.project_key)}/repositories`}
                      className="rounded bg-gray-100 px-1.5 py-0.5 font-medium text-gray-700 hover:bg-gray-200 dark:bg-gray-800 dark:text-gray-300 dark:hover:bg-gray-700"
                    >
                      {project.project_name}
                    </Link>
                  ))}
                </div>
              )}
            </li>
          ))}
        </ul>
      </GlobalPageBody>
    </div>
  )
}
