import { useState } from 'react'
import { useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { RepositorySummary } from '@/components/repositories/RepositorySummary'
import {
  useProjectRepos,
  useAvailableProjectRepos,
  useAssignProjectRepo,
  useUnassignProjectRepo,
} from '@/hooks/useRepositories'
import { selectableRepos } from '@/utils/sourceRepo'
import { getLocalizedError } from '@/utils/apiError'

/** Chooses which namespace catalog repositories this project's items can link to. */
export function ProjectRepositoriesTab() {
  const { t } = useTranslation()
  const { projectKey = '' } = useParams<{ projectKey: string }>()
  const { data: assigned, isLoading } = useProjectRepos(projectKey)
  const { data: available } = useAvailableProjectRepos(projectKey)
  const assignMutation = useAssignProjectRepo(projectKey)
  const unassignMutation = useUnassignProjectRepo(projectKey)
  const [selected, setSelected] = useState('')
  const [error, setError] = useState('')

  const onError = (err: unknown) => setError(getLocalizedError(err, t, 'repositories.assignFailed'))
  const options = selectableRepos(available ?? [], assigned ?? [])

  if (isLoading) {
    return (
      <div className="flex justify-center py-8">
        <Spinner />
      </div>
    )
  }

  return (
    <div className="space-y-6">
      <p className="text-sm text-gray-500 dark:text-gray-400">{t('repositories.projectDescription')}</p>

      {options.length > 0 ? (
        <div className="flex flex-col sm:flex-row sm:items-end gap-2">
          <div className="sm:flex-1">
            <Select label={t('repositories.assignLabel')} value={selected} onChange={(e) => setSelected(e.target.value)}>
              <option value="">{t('repositories.selectPlaceholder')}</option>
              {options.map((r) => (
                <option key={r.id} value={r.id}>{r.name}</option>
              ))}
            </Select>
          </div>
          <Button
            disabled={!selected || assignMutation.isPending}
            onClick={() => {
              setError('')
              assignMutation.mutate(selected, { onSuccess: () => setSelected(''), onError })
            }}
          >
            {t('repositories.assign')}
          </Button>
        </div>
      ) : (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('repositories.noneAvailable')}</p>
      )}

      {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

      {(assigned ?? []).length === 0 ? (
        <p className="py-6 text-center text-sm text-gray-500 dark:text-gray-400">{t('repositories.projectEmpty')}</p>
      ) : (
        <ul className="divide-y divide-gray-100 dark:divide-gray-800 rounded-lg border border-gray-200 dark:border-gray-700">
          {(assigned ?? []).map((repo) => (
            <li key={repo.id} className="flex items-start justify-between gap-3 px-4 py-3">
              <RepositorySummary repo={repo} />
              <Button
                variant="secondary"
                size="sm"
                disabled={unassignMutation.isPending}
                onClick={() => {
                  setError('')
                  unassignMutation.mutate(repo.id, { onError })
                }}
              >
                {t('repositories.unassign')}
              </Button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
