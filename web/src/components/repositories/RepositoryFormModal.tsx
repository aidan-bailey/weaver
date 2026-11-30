import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Modal } from '@/components/ui/Modal'
import { Input } from '@/components/ui/Input'
import { Button } from '@/components/ui/Button'
import type { CreateRepoInput, SourceRepo, UpdateRepoInput } from '@/api/repositories'

interface RepositoryFormModalProps {
  /** The repository to edit; null to add one. */
  repo: SourceRepo | null
  onClose: () => void
  onCreate: (input: CreateRepoInput) => void
  onUpdate: (input: UpdateRepoInput) => void
  isSubmitting: boolean
  error: string
}

export function RepositoryFormModal({ repo, onClose, onCreate, onUpdate, isSubmitting, error }: RepositoryFormModalProps) {
  const { t } = useTranslation()
  const [url, setUrl] = useState('')
  const [name, setName] = useState(repo?.name ?? '')
  const [token, setToken] = useState('')
  const [clearToken, setClearToken] = useState(false)

  // Tokens only apply to GitHub; the API rejects them for other hosts with a
  // translated error, so the create form always offers the field.
  const showToken = repo === null || repo.provider === 'github'

  function handleSubmit(e: FormEvent) {
    e.preventDefault()
    if (repo === null) {
      onCreate({ url: url.trim(), name: name.trim() || undefined, token: token.trim() || undefined })
      return
    }
    const input: UpdateRepoInput = {}
    if (name.trim() !== repo.name) input.name = name.trim()
    if (clearToken) input.token = ''
    else if (token.trim()) input.token = token.trim()
    onUpdate(input)
  }

  return (
    <Modal open onClose={onClose} title={repo ? t('repositories.edit') : t('repositories.add')}>
      <form onSubmit={handleSubmit} className="space-y-4">
        {repo ? (
          <p className="text-sm text-gray-600 dark:text-gray-300 break-all">{repo.url}</p>
        ) : (
          <Input
            label={t('repositories.url')}
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            placeholder={t('repositories.urlPlaceholder')}
            required
            requiredMarker
            autoFocus
          />
        )}
        <Input
          label={t('repositories.name')}
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder={t('repositories.namePlaceholder')}
        />
        {showToken && (
          <div className="space-y-1">
            <Input
              label={t('repositories.token')}
              type="password"
              autoComplete="off"
              value={token}
              disabled={clearToken}
              onChange={(e) => setToken(e.target.value)}
              placeholder={repo?.has_token ? t('repositories.tokenKeep') : ''}
            />
            <p className="text-xs text-gray-500 dark:text-gray-400">
              {repo?.auth === 'app' && !repo.has_token ? t('repositories.tokenNotNeeded') : t('repositories.tokenHint')}
            </p>
            {repo?.has_token && (
              <label className="inline-flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
                <input type="checkbox" checked={clearToken} onChange={(e) => setClearToken(e.target.checked)} />
                {t('repositories.clearToken')}
              </label>
            )}
          </div>
        )}
        {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" disabled={isSubmitting || (repo === null && !url.trim())}>
            {isSubmitting ? t('common.saving') : t('common.save')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
