import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import type { SourceRepo } from '@/api/repositories'
import { useMoveRepoLoomOrigin, useRepoLoomState, useRequestRepoLoomSetup } from '@/hooks/useRepositories'
import { getLocalizedError } from '@/utils/apiError'
import { freshLoomState, repoLoomView } from '@/utils/repoLoom'

interface RepositoryLoomStateProps {
  /** The namespace slug the repository belongs to. */
  slug: string
  repo: SourceRepo
  /** Called with the state's workspace whenever it changes, so the form's select can follow a finished clone. */
  onWorkspace: (workspace: string | null) => void
}

const ACTION_LABEL = {
  move_to_weaver: 'repositories.loom.moveToWeaver',
  move_to_github: 'repositories.loom.moveToGitHub',
  set_up: 'repositories.loom.setUp',
  try_again: 'repositories.loom.tryAgain',
} as const

type MoveTarget = 'weaver' | 'github'

/** Where a repository's loom workspace pushes, the move between Weaver's copy and GitHub, and the automatic set-up's state. */
export function RepositoryLoomState({ slug, repo, onWorkspace }: RepositoryLoomStateProps) {
  const { t } = useTranslation()
  const query = useRepoLoomState(slug, repo.id, true)
  const setup = useRequestRepoLoomSetup(slug, repo.id)
  const move = useMoveRepoLoomOrigin(slug, repo.id)
  // The move the user pressed and has not yet confirmed.
  const [confirming, setConfirming] = useState<MoveTarget | null>(null)

  // Not the cache's answer from an earlier open: it would flip the select back to a stale workspace.
  const state = freshLoomState(query.data, query.isFetchedAfterMount, query.isError)
  const workspace = state ? state.workspace : undefined
  useEffect(() => {
    if (workspace !== undefined) onWorkspace(workspace)
  }, [workspace, onWorkspace])

  if (!state) {
    return query.isError ? (
      <p className="text-xs text-red-600 dark:text-red-400">{getLocalizedError(query.error, t, 'repositories.loom.stateFailed')}</p>
    ) : null
  }

  const view = repoLoomView(state, (key) => t(key))
  // The move's warning outlives the refetch that follows it, whose answer carries none.
  const warning = move.data?.warning || state.warning
  const mutationError = move.error ?? setup.error
  const busy = move.isPending || setup.isPending
  const moveTarget: MoveTarget | null =
    view.action === 'move_to_weaver' ? 'weaver' : view.action === 'move_to_github' ? 'github' : null

  async function confirmMove(target: MoveTarget) {
    try {
      await move.mutateAsync(target)
      setConfirming(null)
    } catch {
      // The error shows under the line from the mutation.
    }
  }

  return (
    <div className="space-y-1" data-testid="repo-loom-state">
      <p className="text-sm text-gray-700 dark:text-gray-300">
        {state.workspace !== null && <span className="mr-1.5 text-gray-500 dark:text-gray-400">{t('repositories.loom.pushesTo')}</span>}
        <span className="font-medium">{t(view.line, view.params)}</span>
      </p>
      {view.hint && <p className="text-xs text-gray-500 dark:text-gray-400">{t(view.hint)}</p>}
      {warning && <p className="text-xs text-amber-700 dark:text-amber-400">{warning}</p>}
      {mutationError && <p className="text-xs text-red-600 dark:text-red-400">{getLocalizedError(mutationError, t, 'repositories.loom.actionFailed')}</p>}
      {moveTarget !== null && confirming === moveTarget ? (
        <div className="space-y-2">
          <p className="text-xs text-gray-600 dark:text-gray-300">
            {t(moveTarget === 'weaver' ? 'repositories.loom.moveToWeaverConfirm' : 'repositories.loom.moveToGitHubConfirm')}
          </p>
          <div className="flex gap-2">
            <Button type="button" size="sm" disabled={busy} onClick={() => confirmMove(moveTarget)}>
              {t('repositories.loom.confirmMove')}
            </Button>
            <Button type="button" size="sm" variant="secondary" disabled={busy} onClick={() => setConfirming(null)}>
              {t('common.cancel')}
            </Button>
          </div>
        </div>
      ) : (
        view.action !== null && (
          <Button
            type="button"
            size="sm"
            variant="secondary"
            disabled={busy}
            onClick={() => {
              if (moveTarget !== null) {
                move.reset()
                setConfirming(moveTarget)
              } else {
                setup.mutate()
              }
            }}
          >
            {t(ACTION_LABEL[view.action])}
          </Button>
        )
      )}
    </div>
  )
}
