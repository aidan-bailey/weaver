import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { MultiSelect } from '@/components/ui/MultiSelect'
import { useItemRepos, useLinkItemRepo, useProjectRepos, useUnlinkItemRepo } from '@/hooks/useRepositories'
import { diffRepoSelection, itemRepoOptions } from '@/utils/sourceRepo'
import { getLocalizedError } from '@/utils/apiError'

interface RepositorySelectProps {
  projectKey: string
  itemNumber: number
  readOnly?: boolean
}

/** The work item sidebar's repository field: pick which repositories the item links to. */
export function RepositorySelect({ projectKey, itemNumber, readOnly = false }: RepositorySelectProps) {
  const { t } = useTranslation()
  const { data: links } = useItemRepos(projectKey, itemNumber)
  const { data: assigned } = useProjectRepos(projectKey)
  const linkMutation = useLinkItemRepo(projectKey, itemNumber)
  const unlinkMutation = useUnlinkItemRepo(projectKey, itemNumber)
  const [error, setError] = useState('')

  const linked = links ?? []
  const options = itemRepoOptions(assigned ?? [], linked)
  const selected = linked.map((r) => r.id)
  const names = linked.map((r) => r.name).sort((a, b) => a.localeCompare(b, undefined, { sensitivity: 'base' }))
  const summary = names.length > 0 ? names.join(', ') : t('repositories.formPlaceholder')

  async function onChange(next: string[]) {
    const { link, unlink } = diffRepoSelection(selected, next)
    setError('')
    try {
      await Promise.all([...link.map((id) => linkMutation.mutateAsync(id)), ...unlink.map((id) => unlinkMutation.mutateAsync(id))])
    } catch (err) {
      setError(getLocalizedError(err, t, 'repositories.linkFailed'))
    }
  }

  let control: React.ReactNode
  if (readOnly) {
    control = <p className="text-sm text-gray-700 dark:text-gray-300 break-words">{names.length > 0 ? names.join(', ') : t('repositories.itemEmpty')}</p>
  } else if (options.length === 0) {
    control = <p className="text-xs text-gray-500 dark:text-gray-400">{t('repositories.noProjectRepos')}</p>
  } else {
    control = (
      <MultiSelect
        options={options.map((r) => ({ value: r.id, label: r.name }))}
        selected={selected}
        onChange={onChange}
        placeholder={summary}
        searchable={options.length > 8}
      />
    )
  }

  return (
    <div>
      <label className="block text-xs font-medium text-gray-500 dark:text-gray-400 mb-1">{t('repositories.formField')}</label>
      {control}
      {error && <p className="text-xs text-red-600 dark:text-red-400 mt-1">{error}</p>}
    </div>
  )
}
