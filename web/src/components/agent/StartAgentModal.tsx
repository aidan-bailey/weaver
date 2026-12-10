import { useState, type FormEvent, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Modal } from '@/components/ui/Modal'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { useItemRepos } from '@/hooks/useRepositories'
import { useAgentLaunchOptions, useStartAgentSession } from '@/hooks/useAgentSession'
import {
  agentAccountChoices,
  agentAccountLabel,
  agentLaunchChoices,
  agentLaunchOptionLabel,
  agentRepoChoices,
  agentSelectedAccount,
  agentSelectedLaunchValue,
  agentStartBlocked,
  repoDisplayName,
} from '@/utils/agentSession'
import { agentEnvSelection, toggleAgentEnvPick } from '@/utils/agentEnv'
import { getLocalizedError } from '@/utils/apiError'
import { SplitWorkItemModal } from './SplitWorkItemModal'
import { BORDER, ERROR_TEXT, MUTED, TEXT_INPUT } from './styles'

interface StartAgentModalProps {
  projectKey: string
  itemNumber: number
  namespace?: string
  displayId: string
  onClose: () => void
  onStarted: () => void
}

export function StartAgentModal({ projectKey, itemNumber, namespace, displayId, onClose, onStarted }: StartAgentModalProps): ReactElement {
  const { t } = useTranslation()
  const { data: repos, isLoading } = useItemRepos(projectKey, itemNumber, namespace)
  const choices = agentRepoChoices(repos ?? [])
  const [repoId, setRepoId] = useState('')
  const selected = repoId || choices.preselect
  // The account picker shows only with two or more accounts from loom, and the model and effort pickers
  // with any values loom offers; loading or a failure hides them all, and the start then leaves each
  // to the workspace's setting. While a picker shows, its selection is sent, the default included.
  // The fetch time stands in for "now" when judging a stale sample (Date.now() in render is impure).
  const launch = useAgentLaunchOptions(projectKey, itemNumber, selected, namespace)
  const accounts = agentAccountChoices(launch.data, launch.dataUpdatedAt)
  const [account, setAccount] = useState('')
  const selectedAccount = agentSelectedAccount(accounts, account)
  const models = agentLaunchChoices(launch.data?.models, launch.data?.model)
  const [model, setModel] = useState('')
  const selectedModel = agentSelectedLaunchValue(models, model)
  const efforts = agentLaunchChoices(launch.data?.efforts, launch.data?.effort)
  const [effort, setEffort] = useState('')
  const selectedEffort = agentSelectedLaunchValue(efforts, effort)
  // The ticked variables follow the repository: picks made on another repository no longer apply, and
  // until the user picks, the repository's defaults are ticked. While the launch options load or fail,
  // there is no section and no `env` is sent, so the session gets the repository's defaults.
  const [envPicks, setEnvPicks] = useState<{ repo: string; names: string[] } | null>(null)
  const envOptions = launch.data?.env ?? []
  const envSelection = agentEnvSelection(envOptions, envPicks?.repo === selected ? envPicks.names : null)
  const [instructions, setInstructions] = useState('')
  const [error, setError] = useState('')
  const start = useStartAgentSession(projectKey, itemNumber, namespace)
  const [splitting, setSplitting] = useState(false)
  const blocked = agentStartBlocked(repos ?? [])

  // Awaited, not a per-call onSuccess: the start's refetch turns the header's
  // Start button into the session badge, which unmounts this modal before the
  // mutation settles, and TanStack Query skips per-call callbacks after unmount.
  async function submit(e: FormEvent) {
    e.preventDefault()
    setError('')
    try {
      await start.mutateAsync({
        source_repository_id: selected || undefined,
        instructions: instructions.trim() || undefined,
        account: selectedAccount || undefined,
        model: selectedModel || undefined,
        effort: selectedEffort || undefined,
        env: launch.data ? envSelection : undefined,
      })
    } catch (err) {
      setError(getLocalizedError(err, t, 'agent.startFailed'))
      return
    }
    onStarted()
  }

  if (splitting) {
    return <SplitWorkItemModal projectKey={projectKey} itemNumber={itemNumber} namespace={namespace} displayId={displayId} onClose={onClose} />
  }

  if (blocked) {
    // An agent works in one repository: offer to split the item instead.
    const count = repos!.length
    return (
      <Modal open onClose={onClose} title={t('agent.startTitle', { displayId })}>
        <div className="space-y-4">
          <p className="text-sm text-gray-700 dark:text-gray-300">{t('agent.multiRepoExplain', { count })}</p>
          <ul className="list-disc space-y-1 pl-5 text-sm text-gray-700 dark:text-gray-300">
            {repos!.map((r) => (
              <li key={r.id} className="font-mono text-xs">{repoDisplayName(r)}</li>
            ))}
          </ul>
          <p className={`text-sm ${MUTED}`}>{t('agent.multiRepoSplitHint')}</p>
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" onClick={onClose}>{t('common.cancel')}</Button>
            <Button type="button" onClick={() => setSplitting(true)}>{t('agent.splitInto', { count })}</Button>
          </div>
        </div>
      </Modal>
    )
  }

  return (
    <Modal open onClose={onClose} title={t('agent.startTitle', { displayId })}>
      <form onSubmit={(e) => void submit(e)} className="space-y-4">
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
        {accounts && (
          <Select label={t('agent.account')} value={selectedAccount} onChange={(e) => setAccount(e.target.value)}>
            {accounts.options.map((o) => (
              <option key={o.name} value={o.name}>{agentAccountLabel(o, t, launch.dataUpdatedAt)}</option>
            ))}
          </Select>
        )}
        {(models || efforts) && (
          <div className="grid grid-cols-2 gap-3">
            {models && (
              <Select label={t('agent.model')} value={selectedModel} onChange={(e) => setModel(e.target.value)}>
                {models.options.map((o) => (
                  <option key={o.value} value={o.value}>{agentLaunchOptionLabel(o, t)}</option>
                ))}
              </Select>
            )}
            {efforts && (
              <Select label={t('agent.effort')} value={selectedEffort} onChange={(e) => setEffort(e.target.value)}>
                {efforts.options.map((o) => (
                  <option key={o.value} value={o.value}>{agentLaunchOptionLabel(o, t)}</option>
                ))}
              </Select>
            )}
          </div>
        )}
        {envOptions.length > 0 && (
          <fieldset className="space-y-1">
            <legend className="text-sm font-medium text-gray-700 dark:text-gray-300">{t('agent.environment')}</legend>
            <ul className={`divide-y divide-gray-200 rounded-lg border dark:divide-gray-700 ${BORDER}`}>
              {envOptions.map((o) => (
                <li key={o.name} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
                  <label className="flex min-w-0 items-center gap-2">
                    <input
                      type="checkbox"
                      aria-label={o.name}
                      checked={envSelection.includes(o.name)}
                      onChange={() => setEnvPicks({ repo: selected, names: toggleAgentEnvPick(envSelection, o.name, envOptions) })}
                      className="h-4 w-4 rounded border-gray-300 text-indigo-600 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800"
                    />
                    <span className="min-w-0 truncate font-mono text-xs text-gray-900 dark:text-gray-100">{o.name}</span>
                  </label>
                  {o.secret && <Badge>{t('agentEnv.manager.secretBadge')}</Badge>}
                  <span className={`text-xs ${MUTED}`}>
                    {o.owner === 'project'
                      ? t('agentEnv.owner.project', { key: projectKey })
                      : o.owner === 'namespace'
                        ? t('agentEnv.owner.namespace')
                        : t('agentEnv.owner.repository')}
                  </span>
                </li>
              ))}
            </ul>
          </fieldset>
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
