import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { RepositorySummary } from '@/components/repositories/RepositorySummary'
import { useItemRepos, useLinkItemRepo, useProjectRepos, useUnlinkItemRepo } from '@/hooks/useRepositories'
import { selectableRepos } from '@/utils/sourceRepo'
import { getLocalizedError } from '@/utils/apiError'

interface RepositoryListProps {
  projectKey: string
  itemNumber: number
  readOnly?: boolean
}

export function RepositoryList({ projectKey, itemNumber, readOnly = false }: RepositoryListProps) {
  const { t } = useTranslation()
  const { data: links, isLoading } = useItemRepos(projectKey, itemNumber)
  const { data: assigned } = useProjectRepos(projectKey)
  const linkMutation = useLinkItemRepo(projectKey, itemNumber)
  const unlinkMutation = useUnlinkItemRepo(projectKey, itemNumber)
  const [selected, setSelected] = useState('')
  const [error, setError] = useState('')

  const onError = (err: unknown) => setError(getLocalizedError(err, t, 'repositories.linkFailed'))
  const options = selectableRepos(assigned ?? [], links ?? [])

  if (isLoading) return <Spinner size="sm" />

  return (
    <div className="space-y-4">
      {!readOnly && (
        <div className="pb-3 border-b border-gray-100 dark:border-gray-700">
          {(assigned ?? []).length === 0 ? (
            <p className="text-sm text-gray-500 dark:text-gray-400">{t('repositories.noProjectRepos')}</p>
          ) : (
            <div className="flex flex-col sm:flex-row sm:items-end gap-2">
              <div className="sm:flex-1">
                <Select label={t('repositories.linkLabel')} value={selected} onChange={(e) => setSelected(e.target.value)}>
                  <option value="">{t('repositories.selectPlaceholder')}</option>
                  {options.map((r) => (
                    <option key={r.id} value={r.id}>{r.name}</option>
                  ))}
                </Select>
              </div>
              <Button
                className="py-2 text-sm shrink-0"
                disabled={!selected || linkMutation.isPending}
                onClick={() => {
                  setError('')
                  linkMutation.mutate(selected, { onSuccess: () => setSelected(''), onError })
                }}
              >
                {t('repositories.link')}
              </Button>
            </div>
          )}
        </div>
      )}

      {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

      {(links ?? []).length === 0 ? (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('repositories.itemEmpty')}</p>
      ) : (
        <div className="space-y-2">
          {(links ?? []).map((link) => (
            <div key={link.id} className="group/repolink flex items-start justify-between gap-2 py-1.5">
              <RepositorySummary
                repo={link}
                extra={!link.assigned && <span className="italic">{t('repositories.notAssigned')}</span>}
              />
              {!readOnly && (
                <button
                  type="button"
                  className="group/del relative inline-flex items-center justify-center w-7 h-7 rounded-md text-red-400 hover:text-red-600 hover:bg-red-50 dark:text-red-400 dark:hover:text-red-300 dark:hover:bg-red-900/30 transition-colors can-hover:opacity-0 group-hover/repolink:opacity-100 focus-visible:opacity-100 shrink-0"
                  onClick={() => {
                    setError('')
                    unlinkMutation.mutate(link.id, { onError })
                  }}
                  aria-label={t('common.remove')}
                >
                  <svg className="w-4 h-4" fill="none" viewBox="0 0 16 16" stroke="currentColor" strokeWidth="1.5">
                    <path strokeLinecap="round" strokeLinejoin="round" d="M3 4.5h10M6.5 4.5V3a1 1 0 011-1h1a1 1 0 011 1v1.5M5 4.5v8a1 1 0 001 1h4a1 1 0 001-1v-8" />
                  </svg>
                  <span className="pointer-events-none absolute bottom-full left-1/2 -translate-x-1/2 mb-1.5 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/del:opacity-100 transition-opacity">
                    {t('common.remove')}
                  </span>
                </button>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  )
}
