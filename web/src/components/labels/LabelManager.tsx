import { useEffect, useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Check, Plus } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import type { Label, LabelInput, LabelScopeRef } from '@/api/labelTypes'
import { useCreateLabel, useDeleteLabel, useLabels, useUpdateLabel } from '@/hooks/useLabels'
import { getLocalizedError } from '@/utils/apiError'
import { splitOwnLabels } from '@/utils/labels'
import { LabelChip } from './LabelChip'
import { LabelForm } from './LabelForm'

interface LabelManagerProps {
  scopeRef: LabelScopeRef
  /** Whether the viewer may create labels here; each row's Edit and Delete follow that label's own `can_manage`. */
  canManage: boolean
  /** The heading above the list. */
  title: string
}

/** What the single dialog shows: the form (a null label is New), or the delete confirmation. */
type Dialog = { kind: 'form'; label: Label | null } | { kind: 'delete'; label: Label }

const SAVED_MS = 2000

/**
 * The labels managed at one level, then those that reach it from elsewhere, read-only.
 * New and Edit share one dialog, and Delete swaps it for a confirmation: never two open.
 */
export function LabelManager({ scopeRef, canManage, title }: LabelManagerProps) {
  const { t } = useTranslation()
  const headingId = useId()
  const inheritedId = useId()
  const { data: labels, isLoading, isError } = useLabels(scopeRef)
  const create = useCreateLabel(scopeRef)
  const update = useUpdateLabel()
  const remove = useDeleteLabel()
  const [dialog, setDialog] = useState<Dialog | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [savedId, setSavedId] = useState<string | null>(null)
  const savedTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)

  useEffect(() => () => clearTimeout(savedTimer.current), [])

  const { own, inherited } = splitOwnLabels(labels ?? [], scopeRef)
  const pending = create.isPending || update.isPending || remove.isPending

  function open(next: Dialog) {
    setError(null)
    setDialog(next)
  }

  function flashSaved(id: string) {
    clearTimeout(savedTimer.current)
    setSavedId(id)
    savedTimer.current = setTimeout(() => setSavedId(null), SAVED_MS)
  }

  async function save(input: LabelInput) {
    if (dialog?.kind !== 'form') return
    setError(null)
    try {
      const saved = dialog.label
        ? await update.mutateAsync({ id: dialog.label.id, patch: input })
        : await create.mutateAsync(input)
      setDialog(null)
      flashSaved(saved.id)
    } catch (err) {
      setError(getLocalizedError(err, t, 'labels.form.saveFailed'))
    }
  }

  async function confirmDelete() {
    if (dialog?.kind !== 'delete') return
    setError(null)
    try {
      await remove.mutateAsync(dialog.label.id)
      setDialog(null)
    } catch (err) {
      setError(getLocalizedError(err, t, 'labels.manager.deleteFailed'))
    }
  }

  function where(label: Label): string {
    switch (label.scope) {
      case 'global':
        return t('labels.where.global')
      case 'namespace':
        return t('labels.where.namespace', { owner: label.namespace ?? '' })
      case 'project':
        return t('labels.where.project', { owner: label.project_key ?? '' })
      case 'repository':
        return t('labels.where.repository', { owner: label.repository_name ?? '' })
    }
  }

  const dialogTitle =
    dialog?.kind === 'delete'
      ? t('labels.manager.deleteTitle', { name: dialog.label.name })
      : dialog?.label
        ? t('labels.manager.editTitle')
        : t('labels.manager.newTitle')

  return (
    <div className="space-y-4">
      <div className="flex items-start justify-between gap-4">
        <h3 id={headingId} className="text-base font-semibold text-gray-900 dark:text-gray-100">
          {title}
        </h3>
        {canManage && (
          <Button className="shrink-0" onClick={() => open({ kind: 'form', label: null })}>
            <Plus className="mr-1 h-4 w-4" aria-hidden="true" />
            {t('labels.manager.new')}
          </Button>
        )}
      </div>

      {isLoading && <Spinner />}
      {isError && <p className="text-sm text-red-600 dark:text-red-400">{t('labels.manager.loadFailed')}</p>}
      {labels && own.length === 0 && (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('labels.manager.empty')}</p>
      )}

      {own.length > 0 && (
        <ul
          aria-labelledby={headingId}
          className="divide-y divide-gray-200 rounded-lg border border-gray-200 dark:divide-gray-700 dark:border-gray-700"
        >
          {own.map((label) => (
            <li key={label.id} className="flex flex-wrap items-center gap-3 px-4 py-3">
              <div className="flex min-w-0 flex-1 basis-48 flex-wrap items-center gap-x-3 gap-y-1">
                <LabelChip label={label} truncate />
                {savedId === label.id && (
                  <>
                    <Check className="h-4 w-4 text-green-500 animate-[pulse_0.6s_ease-in-out_2]" aria-hidden="true" />
                    <span role="status" className="sr-only">
                      {t('common.saved')}
                    </span>
                  </>
                )}
                {label.description && (
                  <span className="min-w-0 truncate text-sm text-gray-600 dark:text-gray-300">{label.description}</span>
                )}
              </div>
              <span className="shrink-0 text-xs text-gray-500 dark:text-gray-400">
                {t('labels.manager.items', { count: label.item_count })}
              </span>
              {label.can_manage && (
                <div className="ml-auto flex shrink-0 gap-2">
                  <Button variant="secondary" size="sm" onClick={() => open({ kind: 'form', label })}>
                    {t('labels.manager.edit')}
                  </Button>
                  <Button variant="secondary" size="sm" onClick={() => open({ kind: 'delete', label })}>
                    {t('labels.manager.delete')}
                  </Button>
                </div>
              )}
            </li>
          ))}
        </ul>
      )}

      {inherited.length > 0 && (
        <section className="space-y-2">
          <h4
            id={inheritedId}
            className="text-xs font-semibold uppercase tracking-wide text-gray-500 dark:text-gray-400"
          >
            {t('labels.manager.inherited')}
          </h4>
          <ul
            aria-labelledby={inheritedId}
            className="divide-y divide-gray-200 rounded-lg border border-gray-200 dark:divide-gray-700 dark:border-gray-700"
          >
            {inherited.map((label) => (
              <li key={label.id} className="flex flex-wrap items-center gap-3 px-4 py-3">
                <div className="flex min-w-0 flex-1 basis-48 flex-wrap items-center gap-x-3 gap-y-1">
                  <LabelChip label={label} truncate />
                  <span className="min-w-0 truncate text-sm text-gray-600 dark:text-gray-300">{where(label)}</span>
                </div>
                <span className="shrink-0 text-xs text-gray-500 dark:text-gray-400">
                  {t('labels.manager.items', { count: label.item_count })}
                </span>
              </li>
            ))}
          </ul>
        </section>
      )}

      {/* Not dismissable while a save or delete runs: its error, or its success, needs this dialog. */}
      <Modal open={dialog !== null} onClose={() => setDialog(null)} title={dialogTitle} dismissable={!pending}>
        {dialog?.kind === 'form' && (
          <LabelForm
            key={dialog.label?.id ?? 'new'}
            className="p-0"
            initial={dialog.label ?? undefined}
            submitLabel={dialog.label ? t('labels.form.save') : t('labels.form.create')}
            error={error}
            pending={pending}
            onSubmit={save}
            onCancel={() => setDialog(null)}
          />
        )}
        {dialog?.kind === 'delete' && (
          <div className="space-y-4">
            <p className="text-sm text-gray-600 dark:text-gray-300">
              {t('labels.manager.deleteBody', { count: dialog.label.item_count })}
            </p>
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
                {t('labels.manager.delete')}
              </Button>
            </div>
          </div>
        )}
      </Modal>
    </div>
  )
}
