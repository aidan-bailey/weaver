import { useCallback, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Modal } from '@/components/ui/Modal'
import { Input } from '@/components/ui/Input'
import { Button } from '@/components/ui/Button'
import { Select } from '@/components/ui/Select'
import { Toggle } from '@/components/ui/Toggle'
import type { LoomWorkspace } from '@/api/agentSessions'
import type { CreateRepoInput, SourceRepo, UpdateRepoInput } from '@/api/repositories'
import { buildUpdateRepoInput } from '@/components/repositories/repositoryForm'
import { RepositoryLoomState } from '@/components/repositories/RepositoryLoomState'
import { followWorkspace } from '@/utils/repoLoom'

interface RepositoryFormModalProps {
  /** The repository to edit; null to add one. */
  repo: SourceRepo | null
  onClose: () => void
  onCreate: (input: CreateRepoInput) => void
  onUpdate: (input: UpdateRepoInput) => void
  isSubmitting: boolean
  error: string
  /** Loom's workspaces, when the select should show (loom enabled, a manager, editing); undefined hides it. */
  loomWorkspaces?: LoomWorkspace[]
  /** Loom's workspaces could not be loaded. */
  loomWorkspacesError?: boolean
  /** The repository's namespace slug; with `loomWorkspaces`, shows where the workspace pushes and the move. */
  slug?: string
  /** Show the code intelligence switch (Serena configured, a system administrator, editing). */
  showCodeIntelligence?: boolean
  /** Show the code graph switch (repository copies kept, a system administrator, editing). */
  showCodeGraph?: boolean
}

export function RepositoryFormModal({ repo, onClose, onCreate, onUpdate, isSubmitting, error, loomWorkspaces, loomWorkspacesError, slug, showCodeIntelligence = false, showCodeGraph = false }: RepositoryFormModalProps) {
  const { t } = useTranslation()
  const [url, setUrl] = useState('')
  const [name, setName] = useState(repo?.name ?? '')
  const [token, setToken] = useState('')
  const [clearToken, setClearToken] = useState(false)
  // What the select opened with: a clone that finishes while the dialog is open
  // fills it in only while the user has not changed it, so Save never sends a
  // stale empty value over the workspace the worker set.
  const [openedWith] = useState(repo?.loom_workspace ?? '')
  const [loomWorkspace, setLoomWorkspace] = useState(openedWith)
  const followLoomWorkspace = useCallback(
    (stateWorkspace: string | null) => setLoomWorkspace((current) => followWorkspace(current, openedWith, stateWorkspace)),
    [openedWith],
  )
  const [codeIntelligence, setCodeIntelligence] = useState(repo?.code_intelligence ?? false)
  const [codeGraph, setCodeGraph] = useState(repo?.code_graph ?? false)

  // Tokens only apply to GitHub; the API rejects them for other hosts with a
  // translated error, so the create form always offers the field.
  const showToken = repo === null || repo.provider === 'github'

  function handleSubmit(e: FormEvent) {
    e.preventDefault()
    if (repo === null) {
      onCreate({ url: url.trim(), name: name.trim() || undefined, token: token.trim() || undefined })
      return
    }
    const input = buildUpdateRepoInput(
      repo,
      { name, token, clearToken, loomWorkspace, codeIntelligence, codeGraph },
      { loom: loomWorkspaces !== undefined, codeIntelligence: showCodeIntelligence, codeGraph: showCodeGraph },
    )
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
            autoCapitalize="none"
            autoCorrect="off"
            spellCheck={false}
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
        {repo && loomWorkspaces !== undefined && (
          <div className="space-y-1">
            <Select label={t('repositories.loomWorkspace')} value={loomWorkspace} onChange={(e) => setLoomWorkspace(e.target.value)}>
              <option value="">{t('repositories.loomWorkspaceNone')}</option>
              {loomWorkspace !== '' && !loomWorkspaces.some((w) => w.name === loomWorkspace) && (
                <option value={loomWorkspace}>{loomWorkspace}</option>
              )}
              {loomWorkspaces.map((w) => (
                <option key={w.name} value={w.name}>
                  {w.label && w.label !== w.name ? `${w.label} (${w.name})` : w.name}
                </option>
              ))}
            </Select>
            <p className="text-xs text-gray-500 dark:text-gray-400">
              {loomWorkspacesError ? t('repositories.loomWorkspaceUnavailable') : t('repositories.loomWorkspaceHint')}
            </p>
            {slug && <RepositoryLoomState slug={slug} repo={repo} onWorkspace={followLoomWorkspace} />}
          </div>
        )}
        {repo && showCodeIntelligence && (
          <div className="space-y-1">
            <div className="flex items-center justify-between gap-3">
              <span className="text-sm font-medium text-gray-700 dark:text-gray-300">{t('repositories.codeIntelligence')}</span>
              <Toggle enabled={codeIntelligence} onChange={setCodeIntelligence} label={t('repositories.codeIntelligence')} />
            </div>
            <p className="text-xs text-gray-500 dark:text-gray-400">{t('repositories.codeIntelligenceHint')}</p>
          </div>
        )}
        {repo && showCodeGraph && (
          <div className="space-y-1">
            <div className="flex items-center justify-between gap-3">
              <span className="text-sm font-medium text-gray-700 dark:text-gray-300">{t('repositories.codeGraph')}</span>
              <Toggle enabled={codeGraph} onChange={setCodeGraph} label={t('repositories.codeGraph')} />
            </div>
            <p className="text-xs text-gray-500 dark:text-gray-400">{t('repositories.codeGraphHint')}</p>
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
