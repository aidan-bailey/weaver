import { useState, type FormEvent, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Modal } from '@/components/ui/Modal'
import { Button } from '@/components/ui/Button'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { useItemRepos } from '@/hooks/useRepositories'
import { useStartAgentSession } from '@/hooks/useAgentSession'
import { agentRepoChoices } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import { ERROR_TEXT, MUTED, TEXT_INPUT } from './styles'

interface StartAgentModalProps {
  projectKey: string
  itemNumber: number
  displayId: string
  onClose: () => void
  onStarted: () => void
}

export function StartAgentModal({ projectKey, itemNumber, displayId, onClose, onStarted }: StartAgentModalProps): ReactElement {
  const { t } = useTranslation()
  const { data: repos, isLoading } = useItemRepos(projectKey, itemNumber)
  const choices = agentRepoChoices(repos ?? [])
  const [repoId, setRepoId] = useState('')
  const selected = repoId || choices.preselect
  const [instructions, setInstructions] = useState('')
  const [error, setError] = useState('')
  const start = useStartAgentSession(projectKey, itemNumber)

  function submit(e: FormEvent) {
    e.preventDefault()
    setError('')
    start.mutate(
      { source_repository_id: selected || undefined, instructions: instructions.trim() || undefined },
      { onSuccess: onStarted, onError: (err) => setError(getLocalizedError(err, t, 'agent.startFailed')) },
    )
  }

  return (
    <Modal open onClose={onClose} title={t('agent.startTitle', { displayId })}>
      <form onSubmit={submit} className="space-y-4">
        {isLoading ? (
          <Spinner />
        ) : choices.usable.length === 0 ? (
          <p className={`text-sm ${MUTED}`}>{t('agent.noRepositories')}</p>
        ) : (
          <Select label={t('agent.repository')} value={selected} onChange={(e) => setRepoId(e.target.value)} required>
            {choices.preselect === '' && <option value="" disabled>{t('agent.repository')}</option>}
            {choices.usable.map((r) => (
              <option key={r.id} value={r.id}>{r.full_name ?? r.name}</option>
            ))}
            {choices.unusable.map((r) => (
              <option key={r.id} value={r.id} disabled>{t('agent.repositoryNoWorkspace', { name: r.full_name ?? r.name })}</option>
            ))}
          </Select>
        )}
        <div className="space-y-1">
          <label htmlFor="agent-instructions" className="block text-sm font-medium text-gray-700 dark:text-gray-300">
            {t('agent.instructions')}
          </label>
          <textarea id="agent-instructions" rows={4} value={instructions} onChange={(e) => setInstructions(e.target.value)} className={TEXT_INPUT} />
          <p className={`text-xs ${MUTED}`}>{t('agent.instructionsHint')}</p>
        </div>
        {error && <p className={`text-sm ${ERROR_TEXT}`}>{error}</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="submit" disabled={start.isPending || selected === ''}>
            {start.isPending ? t('agent.starting') : t('agent.start')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
