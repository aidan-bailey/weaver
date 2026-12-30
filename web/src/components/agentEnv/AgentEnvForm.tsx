import { useId, useState } from 'react'
import type { FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { Modal } from '@/components/ui/Modal'
import { Toggle } from '@/components/ui/Toggle'
import type { AgentEnvVar } from '@/api/agentEnvTypes'
import { agentEnvFormError, type AgentEnvFormState } from '@/utils/agentEnv'

interface AgentEnvFormProps {
  /** The variable being edited; absent for a new one. */
  existing?: AgentEnvVar
  /** A server error from the last save, already resolved to text. */
  error?: string | null
  pending: boolean
  onSubmit: (form: AgentEnvFormState) => void
  onClose: () => void
}

/**
 * The Add and Edit dialog of a variable. With edits it is not dismissable: Escape, the close button and
 * Cancel swap the dialog's own title and body for a discard confirmation (never a second `<Modal>`).
 */
export function AgentEnvForm({ existing, error, pending, onSubmit, onClose }: AgentEnvFormProps) {
  const { t } = useTranslation()
  const id = useId()
  // A secret's value is never sent back, so its field starts empty; empty means keep.
  const initial: AgentEnvFormState = {
    name: existing?.name ?? '',
    value: existing && !existing.secret ? (existing.value ?? '') : '',
    secret: existing?.secret ?? true,
  }
  const [form, setForm] = useState<AgentEnvFormState>(initial)
  const [reveal, setReveal] = useState(false)
  const [confirmDiscard, setConfirmDiscard] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)
  // The server's error answers the form as it was sent: an edit hides it until the next save.
  const [editedSinceSave, setEditedSinceSave] = useState(false)

  const dirty = form.name !== initial.name || form.value !== initial.value || form.secret !== initial.secret
  const masked = form.secret && !reveal

  function requestClose() {
    if (pending) return
    if (dirty) setConfirmDiscard(true)
    else onClose()
  }

  function submit(e: FormEvent) {
    e.preventDefault()
    if (pending) return
    const key = agentEnvFormError(form, existing)
    setFormError(key ? t(key) : null)
    if (!key) {
      setEditedSinceSave(false)
      onSubmit(form)
    }
  }

  function edit(next: AgentEnvFormState) {
    setForm(next)
    setEditedSinceSave(true)
  }

  const shownError = formError ?? (editedSinceSave ? null : error)

  return (
    <Modal
      open
      onClose={requestClose}
      title={confirmDiscard ? t('agentEnv.discard.title') : existing ? t('agentEnv.form.editTitle', { name: existing.name }) : t('agentEnv.form.addTitle')}
      dismissable={!dirty && !pending}
      // While the discard prompt is up it owns Escape and goes back to the form.
      onEscape={() => (confirmDiscard ? setConfirmDiscard(false) : requestClose())}
    >
      {confirmDiscard ? (
        <div className="space-y-4">
          <p className="text-sm text-gray-700 dark:text-gray-300">{t('common.discard.body')}</p>
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setConfirmDiscard(false)}>
              {t('common.discard.keep')}
            </Button>
            <Button variant="danger" autoFocus onClick={onClose}>
              {t('common.discard.confirm')}
            </Button>
          </div>
        </div>
      ) : (
        <form onSubmit={submit} className="space-y-4" noValidate>
          <Input
            id={`${id}-name`}
            label={t('agentEnv.form.name')}
            requiredMarker
            autoFocus
            autoCapitalize="characters"
            autoCorrect="off"
            spellCheck={false}
            autoComplete="off"
            className="font-mono"
            value={form.name}
            onChange={(e) => edit({ ...form, name: e.target.value })}
            disabled={pending}
          />
          <div className="flex items-center justify-between gap-3">
            <span className="text-sm font-medium text-gray-700 dark:text-gray-300">
              {t('agentEnv.form.secret')}
            </span>
            <Toggle
              enabled={form.secret}
              label={t('agentEnv.form.secret')}
              disabled={pending}
              onChange={(secret) => edit({ ...form, secret })}
            />
          </div>
          <div className="space-y-1">
            <Input
              id={`${id}-value`}
              label={t('agentEnv.form.value')}
              type={masked ? 'password' : 'text'}
              autoCapitalize="none"
              autoCorrect="off"
              spellCheck={false}
              autoComplete="new-password"
              className="font-mono"
              value={form.value}
              onChange={(e) => edit({ ...form, value: e.target.value })}
              disabled={pending}
            />
            {existing?.secret && form.secret && (
              <p className="text-xs text-gray-500 dark:text-gray-400">{t('agentEnv.form.keepHint')}</p>
            )}
            {form.secret && (
              <button
                type="button"
                onClick={() => setReveal(!reveal)}
                className="text-xs font-medium text-indigo-600 hover:underline focus:outline-none focus:ring-2 focus:ring-indigo-500 dark:text-indigo-400"
              >
                {reveal ? t('agentEnv.form.hideValue') : t('agentEnv.form.showValue')}
              </button>
            )}
          </div>
          {shownError && (
            <p role="alert" className="text-sm text-red-600 dark:text-red-400">
              {shownError}
            </p>
          )}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" onClick={requestClose} disabled={pending}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" disabled={pending}>
              {t('common.save')}
            </Button>
          </div>
        </form>
      )}
    </Modal>
  )
}
