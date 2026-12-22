import { useEffect, useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Check, Plus } from 'lucide-react'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import type { AgentEnvScopeRef, AgentEnvVar } from '@/api/agentEnvTypes'
import { useAgentEnv, useCreateAgentEnv, useDeleteAgentEnv, useUpdateAgentEnv } from '@/hooks/useAgentEnv'
import { agentEnvPatch, type AgentEnvFormState } from '@/utils/agentEnv'
import { getLocalizedError } from '@/utils/apiError'
import { AgentEnvDefaultsEditor } from './AgentEnvDefaultsEditor'
import { AgentEnvForm } from './AgentEnvForm'

interface AgentEnvManagerProps {
  scopeRef: AgentEnvScopeRef
  /** The heading above the list. */
  title: string
  /** The repository's name, which its defaults checklist names in its heading; only the repository scope uses it. */
  name?: string
  /** Called with whether the repository's defaults checklist holds unsaved changes; pass a stable function. */
  onDirtyChange?: (dirty: boolean) => void
}

/** What the single dialog shows: the form (no variable is Add), or the delete confirmation. */
type Dialog = { kind: 'form'; variable: AgentEnvVar | null } | { kind: 'delete'; variable: AgentEnvVar }

const SAVED_MS = 2000
const MASK = '••••••••'

/**
 * The variables one owner defines, and for a repository the checklist of those its agents are given
 * by default. Add and Edit share one dialog, and Delete swaps it for a confirmation: never two open.
 */
export function AgentEnvManager({ scopeRef, title, name, onDirtyChange }: AgentEnvManagerProps) {
  const { t, i18n } = useTranslation()
  const headingId = useId()
  const { data: variables, isLoading, isError } = useAgentEnv(scopeRef)
  const create = useCreateAgentEnv(scopeRef)
  const update = useUpdateAgentEnv(scopeRef)
  const remove = useDeleteAgentEnv(scopeRef)
  const [dialog, setDialog] = useState<Dialog | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [savedName, setSavedName] = useState<string | null>(null)
  const savedTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)

  useEffect(() => () => clearTimeout(savedTimer.current), [])

  const pending = create.isPending || update.isPending || remove.isPending

  function open(next: Dialog) {
    setError(null)
    setDialog(next)
  }

  function flashSaved(name: string) {
    clearTimeout(savedTimer.current)
    setSavedName(name)
    savedTimer.current = setTimeout(() => setSavedName(null), SAVED_MS)
  }

  async function save(form: AgentEnvFormState) {
    if (dialog?.kind !== 'form') return
    setError(null)
    try {
      const existing = dialog.variable
      let sent = true
      if (existing) {
        const patch = agentEnvPatch(existing, form)
        // Nothing changed: there is nothing to send, and nothing was saved.
        sent = Object.keys(patch).length > 0
        if (sent) await update.mutateAsync({ name: existing.name, patch })
      } else {
        await create.mutateAsync(form)
      }
      setDialog(null)
      if (sent) flashSaved(form.name)
    } catch (err) {
      setError(getLocalizedError(err, t, 'agentEnv.form.saveFailed'))
    }
  }

  async function confirmDelete() {
    if (dialog?.kind !== 'delete') return
    setError(null)
    try {
      await remove.mutateAsync(dialog.variable.name)
      setDialog(null)
    } catch (err) {
      setError(getLocalizedError(err, t, 'agentEnv.manager.deleteFailed'))
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <h3 id={headingId} className="text-base font-semibold text-gray-900 dark:text-gray-100">
            {title}
          </h3>
          <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('agentEnv.note')}</p>
        </div>
        <Button className="shrink-0" onClick={() => open({ kind: 'form', variable: null })}>
          <Plus className="mr-1 h-4 w-4" aria-hidden="true" />
          {t('agentEnv.manager.add')}
        </Button>
      </div>

      {isLoading && <Spinner />}
      {isError && <p className="text-sm text-red-600 dark:text-red-400">{t('agentEnv.manager.loadFailed')}</p>}
      {variables && variables.length === 0 && (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('agentEnv.manager.empty')}</p>
      )}

      {variables && variables.length > 0 && (
        <ul
          aria-labelledby={headingId}
          className="divide-y divide-gray-200 rounded-lg border border-gray-200 dark:divide-gray-700 dark:border-gray-700"
        >
          {variables.map((variable) => (
            <li key={variable.name} className="flex flex-wrap items-center gap-3 px-4 py-3">
              <div className="flex min-w-0 flex-1 basis-64 flex-wrap items-center gap-x-3 gap-y-1">
                <span className="min-w-0 break-all font-mono text-sm font-medium text-gray-900 dark:text-gray-100">{variable.name}</span>
                {variable.secret ? (
                  <>
                    <span className="font-mono text-sm text-gray-500 dark:text-gray-400">{MASK}</span>
                    <Badge>{t('agentEnv.manager.secretBadge')}</Badge>
                  </>
                ) : (
                  <span className="min-w-0 max-w-full truncate font-mono text-sm text-gray-700 dark:text-gray-300">
                    {variable.value}
                  </span>
                )}
                {savedName === variable.name && (
                  <>
                    <Check className="h-4 w-4 text-green-500 animate-[pulse_0.6s_ease-in-out_2]" aria-hidden="true" />
                    <span role="status" className="sr-only">
                      {t('common.saved')}
                    </span>
                  </>
                )}
              </div>
              <span className="shrink-0 text-xs text-gray-500 dark:text-gray-400">
                {t('agentEnv.manager.updated', { time: new Date(variable.updated_at).toLocaleString(i18n.language) })}
              </span>
              <div className="ml-auto flex shrink-0 gap-2">
                <Button variant="secondary" size="sm" onClick={() => open({ kind: 'form', variable })}>
                  {t('common.edit')}
                </Button>
                <Button variant="secondary" size="sm" onClick={() => open({ kind: 'delete', variable })}>
                  {t('common.delete')}
                </Button>
              </div>
            </li>
          ))}
        </ul>
      )}

      {/* The checklist stands on its own query, so a failed variable list doesn't hide it. */}
      {scopeRef.scope === 'repository' && (variables || isError) && (
        <AgentEnvDefaultsEditor
          slug={scopeRef.namespace}
          repositoryId={scopeRef.repositoryId}
          name={name ?? ''}
          ownNames={variables?.map((v) => v.name) ?? []}
          onDirtyChange={onDirtyChange}
        />
      )}

      {dialog?.kind === 'form' && (
        <AgentEnvForm
          key={dialog.variable?.name ?? 'new'}
          existing={dialog.variable ?? undefined}
          error={error}
          pending={pending}
          onSubmit={save}
          onClose={() => setDialog(null)}
        />
      )}
      <Modal
        open={dialog?.kind === 'delete'}
        onClose={() => setDialog(null)}
        title={dialog?.kind === 'delete' ? t('agentEnv.manager.deleteTitle', { name: dialog.variable.name }) : undefined}
        dismissable={!pending}
      >
        {dialog?.kind === 'delete' && (
          <div className="space-y-4">
            <p className="text-sm text-gray-600 dark:text-gray-300">{t('agentEnv.manager.deleteBody')}</p>
            {error && (
              <p role="alert" className="text-sm text-red-600 dark:text-red-400">
                {error}
              </p>
            )}
            <div className="flex justify-end gap-2">
              <Button variant="secondary" onClick={() => setDialog(null)} disabled={pending}>
                {t('common.cancel')}
              </Button>
              <Button variant="danger" onClick={confirmDelete} disabled={pending}>
                {t('common.delete')}
              </Button>
            </div>
          </div>
        )}
      </Modal>
    </div>
  )
}
