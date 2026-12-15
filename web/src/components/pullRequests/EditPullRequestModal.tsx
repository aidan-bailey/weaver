import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { Modal } from '@/components/ui/Modal'
import { ERROR_TEXT, TEXT_INPUT } from '@/components/agent/styles'
import type { PullRequestDetail, UpdatePullRequestInput } from '@/api/pullRequests'
import { useUpdatePullRequest } from '@/hooks/usePullRequests'
import { getLocalizedError } from '@/utils/apiError'

interface EditPullRequestModalProps {
  projectKey: string
  pr: PullRequestDetail
  onClose: () => void
  /** Called once the change is saved, after the dialog closes. */
  onSaved: () => void
}

/** Edits the title and the description; only a field that changed is sent. */
export function EditPullRequestModal({ projectKey, pr, onClose, onSaved }: EditPullRequestModalProps) {
  const { t } = useTranslation()
  const update = useUpdatePullRequest(projectKey, pr.repository.id, pr.number)
  const [title, setTitle] = useState(pr.title)
  const [description, setDescription] = useState(pr.description)
  const [error, setError] = useState('')

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (update.isPending) return
    const trimmed = title.trim()
    if (trimmed === '') {
      setError(t('pullRequests.open.titleRequired'))
      return
    }
    const body: UpdatePullRequestInput = {}
    if (trimmed !== pr.title) body.title = trimmed
    if (description !== pr.description) body.description = description
    if (Object.keys(body).length === 0) {
      onClose()
      return
    }
    setError('')
    try {
      await update.mutateAsync(body)
      onClose()
      onSaved()
    } catch (err) {
      setError(getLocalizedError(err, t, 'pullRequests.editFailed'))
    }
  }

  return (
    <Modal open onClose={onClose} title={t('pullRequests.edit.title')}>
      <form onSubmit={(e) => void submit(e)} className="space-y-4">
        <Input
          id="edit-pull-request-title"
          label={t('pullRequests.open.titleLabel')}
          requiredMarker
          value={title}
          onChange={(e) => setTitle(e.target.value)}
        />
        <div className="space-y-1">
          <label htmlFor="edit-pull-request-description" className="block text-sm font-medium text-gray-700 dark:text-gray-300">
            {t('pullRequests.open.description')}
          </label>
          <textarea
            id="edit-pull-request-description"
            rows={8}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            className={TEXT_INPUT}
          />
        </div>
        {error && (
          <p role="alert" className={`text-sm ${ERROR_TEXT}`}>
            {error}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button type="submit" disabled={update.isPending}>
            {update.isPending ? t('common.saving') : t('common.save')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
