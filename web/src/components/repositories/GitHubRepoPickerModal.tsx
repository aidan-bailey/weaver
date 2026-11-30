import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { Modal } from '@/components/ui/Modal'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { useGitHubInstallationRepos } from '@/hooks/useGitHubApp'
import { useCreateNamespaceRepo } from '@/hooks/useRepositories'
import type { GitHubInstallation } from '@/api/githubApp'
import { getErrorKey, getLocalizedError } from '@/utils/apiError'
import { filterAppRepos } from '@/utils/githubApp'

interface GitHubRepoPickerModalProps {
  /** Namespace slug ('default' for the System Settings page). */
  slug: string
  /** The installations granted to the namespace; at least one. */
  installations: GitHubInstallation[]
  onClose: () => void
  /** Every selected repository was added (or already was). */
  onAdded: () => void
}

/** Adds repositories to a namespace catalog by picking them from a GitHub App installation. */
export function GitHubRepoPickerModal({ slug, installations, onClose, onAdded }: GitHubRepoPickerModalProps) {
  const { t } = useTranslation()
  const [installationId, setInstallationId] = useState(installations[0]?.id ?? '')
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [failures, setFailures] = useState<Record<string, string>>({})
  const [adding, setAdding] = useState(false)
  const { data, isLoading, error } = useGitHubInstallationRepos(slug, installationId || null)
  const createMutation = useCreateNamespaceRepo(slug)

  const repos = filterAppRepos(data?.repositories ?? [], query)

  function toggle(url: string) {
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(url)) next.delete(url)
      else next.add(url)
      return next
    })
  }

  function switchInstallation(id: string) {
    setInstallationId(id)
    setSelected(new Set())
    setFailures({})
  }

  // Adds one repository at a time through the ordinary create endpoint, so
  // normalization, duplicate checks and the sync event all apply. A
  // repository registered meanwhile (repo_url_in_use) counts as added.
  async function handleAdd() {
    setAdding(true)
    setFailures({})
    const failed: Record<string, string> = {}
    for (const url of Array.from(selected)) {
      try {
        await createMutation.mutateAsync({ url })
      } catch (err) {
        if (getErrorKey(err) !== 'repo_url_in_use') {
          failed[url] = getLocalizedError(err, t, 'repositories.saveFailed')
        }
      }
    }
    setAdding(false)
    if (Object.keys(failed).length === 0) {
      onAdded()
      return
    }
    setFailures(failed)
    setSelected(new Set(Object.keys(failed)))
  }

  return (
    <Modal open onClose={onClose} title={t('githubApp.pickerTitle')} size="wide">
      <div className="space-y-4">
        {installations.length > 1 && (
          <Select
            label={t('githubApp.pickerInstallation')}
            value={installationId}
            disabled={adding}
            onChange={(e) => switchInstallation(e.target.value)}
          >
            {installations.map((inst) => (
              <option key={inst.id} value={inst.id}>
                {inst.account_login}
              </option>
            ))}
          </Select>
        )}
        <Input
          label={t('githubApp.pickerSearch')}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder={t('githubApp.pickerSearchPlaceholder')}
          autoFocus
        />

        {isLoading ? (
          <div className="flex justify-center py-6">
            <Spinner />
          </div>
        ) : error ? (
          <p className="text-sm text-red-600 dark:text-red-400">{getLocalizedError(error, t, 'githubApp.pickerLoadFailed')}</p>
        ) : repos.length === 0 ? (
          <p className="py-4 text-center text-sm text-gray-500 dark:text-gray-400">{t('githubApp.pickerEmpty')}</p>
        ) : (
          <ul className="max-h-80 overflow-y-auto divide-y divide-gray-100 dark:divide-gray-800 rounded-lg border border-gray-200 dark:border-gray-700">
            {repos.map((repo) => (
              <li key={repo.url} className="px-3 py-2">
                <label className="flex items-start gap-3 text-sm">
                  <input
                    type="checkbox"
                    className="mt-0.5"
                    checked={repo.registered || selected.has(repo.url)}
                    disabled={repo.registered || adding}
                    onChange={() => toggle(repo.url)}
                  />
                  <span className="min-w-0 flex-1">
                    <span className="flex flex-wrap items-center gap-2">
                      <span className="truncate font-medium text-gray-900 dark:text-gray-100">{repo.full_name}</span>
                      {repo.private && <Badge color="yellow">{t('repositories.visibility.private')}</Badge>}
                      {repo.archived && <Badge color="gray">{t('repositories.archived')}</Badge>}
                      {repo.registered && (
                        <span className="text-xs text-gray-500 dark:text-gray-400">{t('githubApp.pickerRegistered')}</span>
                      )}
                    </span>
                    {repo.description && (
                      <span className="block text-xs text-gray-500 dark:text-gray-400 line-clamp-1">{repo.description}</span>
                    )}
                    {failures[repo.url] && (
                      <span className="block text-xs text-red-600 dark:text-red-400">{failures[repo.url]}</span>
                    )}
                  </span>
                </label>
              </li>
            ))}
          </ul>
        )}

        {data?.truncated && <p className="text-xs text-gray-500 dark:text-gray-400">{t('githubApp.pickerTruncated')}</p>}

        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose} disabled={adding}>{t('common.cancel')}</Button>
          <Button onClick={handleAdd} disabled={adding || selected.size === 0}>
            {adding ? t('common.saving') : t('githubApp.pickerAdd', { n: selected.size })}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
