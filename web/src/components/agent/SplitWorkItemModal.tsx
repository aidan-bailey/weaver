import { useState, type FormEvent, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { Modal } from '@/components/ui/Modal'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { Spinner } from '@/components/ui/Spinner'
import { useItemRepos } from '@/hooks/useRepositories'
import { useSplitWorkItem, useWorkItem } from '@/hooks/useWorkItems'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import type { WorkItem } from '@/api/workitems'
import type { WorkItemRepo } from '@/api/repositories'
import { defaultSplitTitle, repoDisplayName } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import { itemPath } from '@/utils/globalView'
import { ERROR_TEXT, MUTED } from '@/components/ui/styles'

interface SplitWorkItemModalProps {
  projectKey: string
  itemNumber: number
  namespace?: string
  displayId: string
  onClose: () => void
}

/** Splits a multi-repo item into one item per linked repository, each blocking it, then links to them. */
export function SplitWorkItemModal({ projectKey, itemNumber, namespace, displayId, onClose }: SplitWorkItemModalProps): ReactElement {
  const { t } = useTranslation()
  const { p } = useNamespacePath()
  const { data: item } = useWorkItem(projectKey, itemNumber, namespace)
  const { data: repos, isLoading } = useItemRepos(projectKey, itemNumber, namespace)
  const split = useSplitWorkItem(projectKey, itemNumber, namespace)
  const [titles, setTitles] = useState<Record<string, string>>({})
  const [error, setError] = useState('')
  const [created, setCreated] = useState<WorkItem[] | null>(null)

  const titleFor = (r: WorkItemRepo) => titles[r.id] ?? (item ? defaultSplitTitle(item.title, repoDisplayName(r)) : '')

  function submit(e: FormEvent) {
    e.preventDefault()
    setError('')
    split.mutate(
      (repos ?? []).map((r) => ({ source_repository_id: r.id, title: titleFor(r).trim() || undefined })),
      { onSuccess: setCreated, onError: (err) => setError(getLocalizedError(err, t, 'agent.splitFailed')) },
    )
  }

  if (created) {
    return (
      <Modal open onClose={onClose} title={t('agent.splitTitle', { displayId })}>
        <div className="space-y-4">
          <p className="text-sm text-gray-700 dark:text-gray-300">{t('agent.splitDone', { count: created.length })}</p>
          <ul className="space-y-1">
            {created.map((it) => (
              <li key={it.id} className="text-sm">
                <Link
                  to={namespace ? itemPath(namespace, projectKey, it.item_number) : p(`/projects/${projectKey}/items/${it.item_number}`)}
                  onClick={onClose}
                  className="font-medium text-indigo-600 dark:text-indigo-400 hover:underline"
                >
                  {it.display_id}
                </Link>{' '}
                <span className="text-gray-700 dark:text-gray-300">{it.title}</span>
              </li>
            ))}
          </ul>
          <div className="flex justify-end">
            <Button onClick={onClose}>{t('common.done')}</Button>
          </div>
        </div>
      </Modal>
    )
  }

  return (
    <Modal open onClose={onClose} title={t('agent.splitTitle', { displayId })}>
      {isLoading || !item ? (
        <Spinner />
      ) : (
        <form onSubmit={submit} className="space-y-4">
          {(repos ?? []).map((r) => (
            <Input
              key={r.id}
              label={t('agent.splitItemTitle', { repo: repoDisplayName(r) })}
              value={titleFor(r)}
              onChange={(e) => setTitles((prev) => ({ ...prev, [r.id]: e.target.value }))}
            />
          ))}
          <p className={`text-sm ${MUTED}`}>{t('agent.splitNote')}</p>
          {error && <p className={`text-sm ${ERROR_TEXT}`}>{error}</p>}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" onClick={onClose}>{t('common.cancel')}</Button>
            <Button type="submit" disabled={split.isPending}>{t('agent.split')}</Button>
          </div>
        </form>
      )}
    </Modal>
  )
}
