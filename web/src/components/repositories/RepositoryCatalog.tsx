import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Check, FolderGit2, Pencil, Plus, RefreshCw, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { RepoIconButton } from '@/components/repositories/RepoIconButton'
import { RepositorySummary } from '@/components/repositories/RepositorySummary'
import { RepositoryFormModal } from '@/components/repositories/RepositoryFormModal'
import { GitHubRepoPickerModal } from '@/components/repositories/GitHubRepoPickerModal'
import { useNamespaceGitHubInstallations } from '@/hooks/useGitHubApp'
import { useAuth } from '@/contexts/AuthContext'
import { usePublicSettings } from '@/hooks/useSystemSettings'
import { useLoomSettings, useLoomWorkspaces } from '@/hooks/useAgentSession'
import {
  useNamespaceRepos,
  useCreateNamespaceRepo,
  useUpdateNamespaceRepo,
  useDeleteNamespaceRepo,
  useSyncNamespaceRepo,
} from '@/hooks/useRepositories'
import type { CreateRepoInput, SourceRepo, UpdateRepoInput } from '@/api/repositories'
import { getLocalizedError } from '@/utils/apiError'
import { repoSyncAction } from '@/utils/sourceRepo'

interface RepositoryCatalogProps {
  /** Namespace slug ('default' for the System Settings page). */
  slug: string
  canManage: boolean
  description: string
}

/** Lists and manages one namespace's repository catalog. */
export function RepositoryCatalog({ slug, canManage, description }: RepositoryCatalogProps) {
  const { t } = useTranslation()
  const { data: repos, isLoading } = useNamespaceRepos(slug)
  const createMutation = useCreateNamespaceRepo(slug)
  const updateMutation = useUpdateNamespaceRepo(slug)
  const deleteMutation = useDeleteNamespaceRepo(slug)
  const syncMutation = useSyncNamespaceRepo(slug)
  // Only managers may list the namespace's installations.
  const { data: installations } = useNamespaceGitHubInstallations(slug, canManage)
  const [pickerOpen, setPickerOpen] = useState(false)

  const [formOpen, setFormOpen] = useState(false)
  const { enabled: loomEnabled } = useLoomSettings()
  const showLoom = loomEnabled && canManage
  const { user } = useAuth()
  const { data: publicSettings } = usePublicSettings()
  // Only a system administrator may set it, and only where Serena is configured.
  const showCodeIntelligence = publicSettings?.code_intelligence_available === true && user?.global_role === 'admin'
  // The same, for code graphs, which need Weaver to keep copies of repositories.
  const showCodeGraph = publicSettings?.code_graph_available === true && user?.global_role === 'admin'
  const loomWorkspaces = useLoomWorkspaces(slug, showLoom && formOpen)
  const [editing, setEditing] = useState<SourceRepo | null>(null)
  const [formError, setFormError] = useState('')
  const [deleteTarget, setDeleteTarget] = useState<SourceRepo | null>(null)
  const [savedId, setSavedId] = useState<string | null>(null)

  function flashSaved(id: string) {
    setSavedId(id)
    setTimeout(() => setSavedId(null), 2000)
  }

  function openForm(repo: SourceRepo | null) {
    setEditing(repo)
    setFormError('')
    setFormOpen(true)
  }

  const onSaved = (repo: SourceRepo) => {
    setFormOpen(false)
    flashSaved(repo.id)
  }
  const onSaveError = (err: unknown) => setFormError(getLocalizedError(err, t, 'repositories.saveFailed'))

  function handleCreate(input: CreateRepoInput) {
    createMutation.mutate(input, { onSuccess: onSaved, onError: onSaveError })
  }

  function handleUpdate(input: UpdateRepoInput) {
    if (!editing) return
    updateMutation.mutate({ id: editing.id, input }, { onSuccess: onSaved, onError: onSaveError })
  }

  if (isLoading) {
    return (
      <div className="flex justify-center py-8">
        <Spinner />
      </div>
    )
  }

  const list = repos ?? []

  return (
    <div className="space-y-4">
      <div className="flex items-start justify-between gap-4">
        <p className="text-sm text-gray-500 dark:text-gray-400">{description}</p>
        {canManage && (
          <div className="flex shrink-0 items-center gap-2">
            {(installations?.length ?? 0) > 0 && (
              <Button
                size="sm"
                variant="secondary"
                className="inline-flex items-center gap-1"
                onClick={() => setPickerOpen(true)}
              >
                <FolderGit2 className="w-4 h-4" aria-hidden="true" />
                {t('githubApp.addFromGitHub')}
              </Button>
            )}
            <Button size="sm" className="inline-flex items-center gap-1" onClick={() => openForm(null)}>
              <Plus className="w-4 h-4" aria-hidden="true" />
              {t('repositories.add')}
            </Button>
          </div>
        )}
      </div>

      {list.length === 0 ? (
        <p className="py-6 text-center text-sm text-gray-500 dark:text-gray-400">{t('repositories.empty')}</p>
      ) : (
        <ul className="divide-y divide-gray-100 dark:divide-gray-800 rounded-lg border border-gray-200 dark:border-gray-700">
          {list.map((repo) => {
            const syncAction = repoSyncAction(repo)
            return (
            <li key={repo.id} className="flex flex-col gap-2 px-4 py-3 sm:flex-row sm:items-start sm:justify-between sm:gap-3">
              <RepositorySummary repo={repo} showSync />
              <div className="flex items-center gap-1 shrink-0 self-end sm:self-auto">
                {savedId === repo.id && <Check className="w-4 h-4 text-green-500" aria-hidden="true" />}
                {canManage && syncAction && (
                  <RepoIconButton
                    label={t(syncAction.kind === 'metadata' ? 'repositories.refresh' : 'repositories.syncMirror')}
                    disabled={syncMutation.isPending || syncAction.busy}
                    onClick={() => syncMutation.mutate(repo.id)}
                  >
                    <RefreshCw className="w-4 h-4" aria-hidden="true" />
                  </RepoIconButton>
                )}
                {canManage && (
                  <>
                    <RepoIconButton label={t('common.edit')} onClick={() => openForm(repo)}>
                      <Pencil className="w-4 h-4" aria-hidden="true" />
                    </RepoIconButton>
                    <RepoIconButton label={t('repositories.delete')} danger onClick={() => setDeleteTarget(repo)}>
                      <Trash2 className="w-4 h-4" aria-hidden="true" />
                    </RepoIconButton>
                  </>
                )}
              </div>
            </li>
            )
          })}
        </ul>
      )}

      {formOpen && (
        <RepositoryFormModal
          repo={editing}
          onClose={() => setFormOpen(false)}
          onCreate={handleCreate}
          onUpdate={handleUpdate}
          isSubmitting={createMutation.isPending || updateMutation.isPending}
          error={formError}
          loomWorkspaces={showLoom ? (loomWorkspaces.data ?? []) : undefined}
          loomWorkspacesError={loomWorkspaces.isError}
          slug={slug}
          showCodeIntelligence={showCodeIntelligence}
          showCodeGraph={showCodeGraph}
        />
      )}

      {pickerOpen && installations && installations.length > 0 && (
        <GitHubRepoPickerModal
          slug={slug}
          installations={installations}
          onClose={() => setPickerOpen(false)}
          onAdded={() => setPickerOpen(false)}
        />
      )}

      <Modal open={!!deleteTarget} onClose={() => setDeleteTarget(null)} title={t('repositories.delete')}>
        <p className="text-sm text-gray-600 dark:text-gray-300">
          {t('repositories.deleteConfirm', { name: deleteTarget?.name ?? '' })}
        </p>
        <div className="mt-4 flex justify-end gap-2">
          <Button variant="secondary" onClick={() => setDeleteTarget(null)}>{t('common.cancel')}</Button>
          <Button
            variant="danger"
            disabled={deleteMutation.isPending}
            onClick={() => deleteTarget && deleteMutation.mutate(deleteTarget.id, { onSuccess: () => setDeleteTarget(null) })}
          >
            {deleteMutation.isPending ? t('common.deleting') : t('common.delete')}
          </Button>
        </div>
      </Modal>
    </div>
  )
}
