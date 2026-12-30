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
  agentAccountChoicesFor,
  agentAccountLabel,
  agentLaunchChoicesFor,
  agentLaunchOptionLabel,
  agentRepoChoices,
  agentSelectedAccount,
  agentSelectedLaunchValue,
  agentStartBody,
  agentStartView,
  launchPicksAfterAgent,
  repoDisplayName,
  startBlockedByAgent,
} from '@/utils/agentSession'
import { agentEnvOwnerText, agentEnvSelection, toggleAgentEnvPick } from '@/utils/agentEnv'
import { getLocalizedError } from '@/utils/apiError'
import { SplitWorkItemModal } from './SplitWorkItemModal'
import { BORDER, ERROR_TEXT, MUTED, TEXT_INPUT } from '@/components/ui/styles'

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
  const { data: repos, error: reposError } = useItemRepos(projectKey, itemNumber, namespace)
  const choices = agentRepoChoices(repos ?? [])
  const [repoId, setRepoId] = useState('')
  const selected = repoId || choices.preselect
  // An item with one linked repository starts there. With none or several the API resolves the repository
  // (the project's home repository), so the launch options are read with no repository and the resolved one
  // is used only to send the start and key the env picks, never fed back into the hook.
  const resolve = repos !== undefined && repos.length !== 1
  // The account picker shows only with two or more accounts from loom, and the model and effort pickers
  // with any values loom offers; loading or a failure hides them all, and the start then leaves each
  // to the workspace's setting. While a picker shows, its selection is sent, the default included.
  // The fetch time stands in for "now" when judging a stale sample (Date.now() in render is impure).
  const launch = useAgentLaunchOptions(projectKey, itemNumber, resolve ? '' : selected, namespace, resolve)
  // "Run as": the session agents loom's read lists (absent on an older API). Picking one moves the pickers
  // below to its values; the dialog then sends what they show, plus the agent's key. A picker that is not
  // shown sends nothing, and the server applies the agent's value for it.
  const agents = launch.data?.agents ?? []
  const [agentKey, setAgentKey] = useState('')
  const agent = agents.find((a) => a.key === agentKey) ?? null
  // A picked agent the loaded options no longer list (they are reloading, or it was deleted) holds the start back: it would go out as a plain session.
  const accounts = agentAccountChoicesFor(agentAccountChoices(launch.data, launch.dataUpdatedAt), agent?.account ?? null)
  const [account, setAccount] = useState('')
  const selectedAccount = agentSelectedAccount(accounts, account)
  const models = agentLaunchChoicesFor(launch.data?.models, launch.data?.model, agent?.model ?? null)
  const [model, setModel] = useState('')
  const selectedModel = agentSelectedLaunchValue(models, model)
  const efforts = agentLaunchChoicesFor(launch.data?.efforts, launch.data?.effort, agent?.effort ?? null)
  const [effort, setEffort] = useState('')
  const selectedEffort = agentSelectedLaunchValue(efforts, effort)
  // The ticked variables follow the repository: picks made on another repository no longer apply, and
  // until the user picks, the repository's defaults are ticked. While the launch options load or fail,
  // there is no section and no `env` is sent, so the session gets the repository's defaults.
  const view = agentStartView(repos?.length, resolve ? launch.data?.repository : undefined, launch.error, reposError)
  const homeRepo = view === 'home' ? launch.data?.repository : undefined
  // The repository the start runs in: in the home view the one the dialog shows, so a home repository
  // changed while the dialog was open makes the API refuse (agent_repo_not_home) instead of running elsewhere.
  const startRepoId = homeRepo?.id ?? selected
  const [envPicks, setEnvPicks] = useState<{ repo: string; names: string[] } | null>(null)
  const envOptions = launch.data?.env ?? []
  const envSelection = agentEnvSelection(envOptions, envPicks?.repo === startRepoId ? envPicks.names : null)
  const [instructions, setInstructions] = useState('')
  const [error, setError] = useState('')
  const start = useStartAgentSession(projectKey, itemNumber, namespace)
  const [splitting, setSplitting] = useState(false)
  const repoCount = repos?.length ?? 0

  // Awaited, not a per-call onSuccess: the start's refetch turns the header's
  // Start button into the session badge, which unmounts this modal before the
  // mutation settles, and TanStack Query skips per-call callbacks after unmount.
  async function submit(e: FormEvent) {
    e.preventDefault()
    setError('')
    try {
      await start.mutateAsync(agentStartBody({
        repositoryId: startRepoId,
        instructions,
        account: selectedAccount,
        model: selectedModel,
        effort: selectedEffort,
        env: launch.data ? envSelection : undefined,
      }, agent?.key ?? ''))
    } catch (err) {
      setError(getLocalizedError(err, t, 'agent.startFailed'))
      return
    }
    onStarted()
  }

  function pickAgent(key: string) {
    const picks = launchPicksAfterAgent(agents.find((a) => a.key === key) ?? null)
    setAgentKey(key)
    setAccount(picks.account)
    setModel(picks.model)
    setEffort(picks.effort)
  }

  if (splitting) {
    return <SplitWorkItemModal projectKey={projectKey} itemNumber={itemNumber} namespace={namespace} displayId={displayId} onClose={onClose} />
  }

  if (view === 'split') {
    // An agent works in one repository and no home repository is set: offer to split the item instead.
    const count = repoCount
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
        {agents.length > 0 && (
          <div className="space-y-1">
            <Select label={t('agent.runAs.label')} value={agent?.key ?? ''} onChange={(e) => pickAgent(e.target.value)}>
              <option value="">{t('agent.runAs.plain')}</option>
              {agents.map((a) => (
                <option key={a.key} value={a.key}>{a.name}</option>
              ))}
            </Select>
            {agent?.description && <p className={`text-xs ${MUTED}`}>{agent.description}</p>}
            {agent?.permission_mode && <p className={`text-xs ${MUTED}`}>{t('agent.runAs.permissionMode', { mode: agent.permission_mode })}</p>}
          </div>
        )}
        {view === 'loading' ? (
          <Spinner />
        ) : view === 'none' || (view === 'single' && choices.usable.length === 0) ? (
          <p className={`text-sm ${MUTED}`}>{t('agent.noRepositories')}</p>
        ) : view === 'error' ? (
          <p className={`text-sm ${ERROR_TEXT}`}>{getLocalizedError(reposError ?? launch.error, t, 'agent.startFailed')}</p>
        ) : homeRepo ? (
          <div className="space-y-2">
            <p className="text-sm text-gray-700 dark:text-gray-300">{t('agent.homeRepoRuns', { name: repoDisplayName(homeRepo) })}</p>
            {repoCount > 1 && (
              <>
                <p className="text-sm text-gray-700 dark:text-gray-300">{t('agent.homeRepoLinked', { count: repoCount })}</p>
                <ul className="list-disc space-y-1 pl-5 text-sm text-gray-700 dark:text-gray-300">
                  {repos!.map((r) => (
                    <li key={r.id} className="font-mono text-xs">{repoDisplayName(r)}</li>
                  ))}
                </ul>
              </>
            )}
          </div>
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
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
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
          <fieldset className="min-w-0 space-y-1">
            <legend className="text-sm font-medium text-gray-700 dark:text-gray-300">{t('agent.environment')}</legend>
            <ul className={`divide-y divide-gray-200 rounded-lg border dark:divide-gray-700 ${BORDER}`}>
              {envOptions.map((o) => (
                <li key={o.name} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
                  <label className="flex min-w-0 items-center gap-2">
                    <input
                      type="checkbox"
                      aria-label={o.name}
                      checked={envSelection.includes(o.name)}
                      onChange={() => setEnvPicks({ repo: startRepoId, names: toggleAgentEnvPick(envSelection, o.name, envOptions) })}
                      className="h-4 w-4 shrink-0 rounded border-gray-300 text-indigo-600 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800"
                    />
                    <span className="min-w-0 break-all font-mono text-xs text-gray-900 dark:text-gray-100">{o.name}</span>
                  </label>
                  {o.secret && <Badge>{t('agentEnv.manager.secretBadge')}</Badge>}
                  <span className={`text-xs ${MUTED}`}>{agentEnvOwnerText(t, o.owner, projectKey)}</span>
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
          {(view === 'home' || view === 'error') && repoCount > 1 && (
            <Button type="button" variant="secondary" onClick={() => setSplitting(true)}>{t('agent.splitInto', { count: repoCount })}</Button>
          )}
          <Button type="submit" disabled={start.isPending || startRepoId === '' || (view !== 'single' && view !== 'home') || startBlockedByAgent(agentKey, agents)}>
            {start.isPending ? t('agent.starting') : t('agent.start')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
