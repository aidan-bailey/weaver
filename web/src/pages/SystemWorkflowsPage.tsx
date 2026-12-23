import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  useWorkflows,
  useWorkflow,
  useCreateSystemWorkflow,
  useUpdateSystemWorkflow,
  useDeleteSystemWorkflow,
  useSystemStatuses,
} from '@/hooks/useWorkflows'
import { useSystemSetting, useSetSystemSetting } from '@/hooks/useSystemSettings'
import { useNotification } from '@/contexts/NotificationContext'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { Badge } from '@/components/ui/Badge'
import { Link } from 'react-router-dom'
import { Plus, Pencil, Trash2, ArrowRight, Check, Eye, Bot } from 'lucide-react'
import { Tooltip } from '@/components/ui/Tooltip'
import type { CreateWorkflowInput, WorkflowTransition } from '@/api/workflows'
import { getLocalizedError } from '@/utils/apiError'
import { CATEGORY_COLORS, statusLabel, statusText, transitionLabel } from '@/utils/workflowStatus'
import { useTransitionActionLists } from '@/hooks/useTransitionActions'
import { dropWarnings, type DropWarning } from '@/utils/transitionActions'
import { TransitionBadges } from '@/components/transitionActions/TransitionBadges'
import { WorkflowStatusesEditor } from '@/components/workflows/WorkflowStatusesEditor'
import { WorkflowAgentSettings, WorkflowAgentSettingsView } from '@/components/workflows/WorkflowAgentSettings'
import { agentSettingsInput, keptMergedStatus } from '@/utils/workflowSettings'
import { firstBlankDisplayName, type StatusDraft, type TransitionDraft } from '@/utils/workflowStatusDraft'

export function SystemWorkflowsPage() {
  const { t } = useTranslation()
  const { showNotification } = useNotification()
  const { data: workflows, isLoading } = useWorkflows()

  const [editorOpen, setEditorOpen] = useState(false)
  const [editingWorkflowId, setEditingWorkflowId] = useState<string | null>(null)
  const [viewingWorkflowId, setViewingWorkflowId] = useState<string | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<{ id: string; name: string } | null>(null)
  const [savedId, setSavedId] = useState<string | null>(null)

  const { data: defaultTypeWorkflows } = useSystemSetting<Record<string, string>>('default_type_workflows')
  const setSystemSetting = useSetSystemSetting()

  const deleteMutation = useDeleteSystemWorkflow()

  if (isLoading) {
    return (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    )
  }

  function flashSaved(id: string) {
    setSavedId(id)
    setTimeout(() => setSavedId(null), 2000)
  }

  function handleDelete() {
    if (!deleteTarget) return
    deleteMutation.mutate(deleteTarget.id, {
      onSuccess: () => {
        setDeleteTarget(null)
      },
      onError: (err) => {
        showNotification(getLocalizedError(err, t, 'workflows.deleteError'), 'error')
        setDeleteTarget(null)
      },
    })
  }

  function openEditor(workflowId?: string) {
    setEditingWorkflowId(workflowId ?? null)
    setEditorOpen(true)
  }

  return (
    <div className="max-w-3xl mx-auto space-y-6">
      <div className="sticky-page-header [--page-header-gap:1.5rem]">
        <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100">{t('admin.workflows.title')}</h2>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('admin.workflows.description')}</p>
      </div>

      {/* Workflow Definitions */}
      <div>
        <div className="flex items-center justify-between">
          <h3 className="text-sm font-medium text-gray-500 dark:text-gray-400">
            {t('workflows.definitionsTitle')}
          </h3>
          <Button onClick={() => openEditor()} className="border border-transparent">
            <span className="sm:hidden">{t('workitems.newShort')}</span>
            <span className="hidden sm:inline">{t('workflows.create')}</span>
          </Button>
        </div>
      </div>

      {(!workflows || workflows.length === 0) ? (
        <div className="border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-6 text-center">
          <p className="text-sm text-gray-500 dark:text-gray-400">{t('admin.workflows.noWorkflows')}</p>
          <Button size="sm" variant="secondary" className="mt-3" onClick={() => openEditor()}>
            <Plus className="h-4 w-4 mr-1" />
            {t('workflows.createFirst')}
          </Button>
        </div>
      ) : (
        <div className="border border-gray-200 dark:border-gray-700 rounded-lg divide-y divide-gray-200 dark:divide-gray-700">
          {workflows.map((wf) => (
            <div key={wf.id} className="p-4">
              <div className="flex items-center justify-between mb-2">
                <div>
                  <span className="text-sm font-medium text-gray-900 dark:text-gray-100">{wf.name}</span>
                  {wf.description && (
                    <p className="text-xs text-gray-500 dark:text-gray-400 mt-0.5">{wf.description}</p>
                  )}
                </div>
                <div className="flex items-center gap-1">
                  {savedId === wf.id && <Check className="h-5 w-5 text-green-500 animate-[pulse_0.6s_ease-in-out_2]" />}
                  <Tooltip content={t('admin.workflowActions.open')}>
                    <Link
                      to={`/admin/workflows/${wf.id}/actions`}
                      aria-label={t('admin.workflowActions.openFor', { name: wf.name })}
                      className="inline-flex items-center justify-center font-medium rounded-md focus:outline-none focus:ring-2 focus:ring-offset-2 dark:focus:ring-offset-gray-900 px-2.5 py-1.5 text-xs text-gray-700 hover:bg-gray-100 focus:ring-indigo-500 dark:text-gray-300 dark:hover:bg-gray-700"
                    >
                      <Bot className="h-3.5 w-3.5" />
                    </Link>
                  </Tooltip>
                  <Tooltip content={t('workflows.viewDetails')}>
                    <Button variant="ghost" size="sm" aria-label={t('workflows.viewDetails')} onClick={() => setViewingWorkflowId(wf.id)}>
                      <Eye className="h-3.5 w-3.5" />
                    </Button>
                  </Tooltip>
                  <Tooltip content={t('common.edit')}>
                    <Button
                      variant="ghost"
                      size="sm"
                      aria-label={t('admin.workflows.editFor', { name: wf.name })}
                      onClick={() => openEditor(wf.id)}
                    >
                      <Pencil className="h-3.5 w-3.5" />
                    </Button>
                  </Tooltip>
                  <Tooltip content={wf.is_default ? t('admin.workflows.cannotDeleteDefault') : t('common.delete')}>
                    <span>
                      <Button variant="ghost" size="sm" aria-label={t('common.delete')} onClick={() => setDeleteTarget({ id: wf.id, name: wf.name })} disabled={wf.is_default}>
                        <Trash2 className={`h-3.5 w-3.5 ${wf.is_default ? 'text-gray-300 dark:text-gray-600' : 'text-red-500'}`} />
                      </Button>
                    </span>
                  </Tooltip>
                </div>
              </div>
              <div className="flex flex-wrap gap-1.5">
                {wf.statuses.map((s) => (
                  <Badge key={s.name} color={CATEGORY_COLORS[s.category] ?? 'gray'}>
                    {statusText(t, s.name, s.display_name)}
                  </Badge>
                ))}
              </div>
            </div>
          ))}
        </div>
      )}

      {/* Default Workflow Mapping */}
      <div>
        <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100">{t('admin.workflows.defaultMappingTitle')}</h2>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('admin.workflows.defaultMappingDescription')}</p>
      </div>

      <div className="border border-gray-200 dark:border-gray-700 rounded-lg divide-y divide-gray-200 dark:divide-gray-700">
        {['task', 'ticket', 'bug', 'feedback', 'epic'].map((itemType) => {
          const currentWfId = (defaultTypeWorkflows as Record<string, string> | undefined)?.[itemType] ?? ''
          return (
            <div key={itemType} className="flex items-center justify-between gap-3 p-3">
              <span className="shrink-0 text-sm font-medium text-gray-900 dark:text-gray-100">
                {t(`workitems.types.${itemType}`)}
              </span>
              <div className="flex min-w-0 items-center gap-2">
                {savedId === `dtw:${itemType}` && (
                  <Check className="h-5 w-5 shrink-0 text-green-500 animate-[pulse_0.6s_ease-in-out_2]" />
                )}
                <select
                  aria-label={t(`workitems.types.${itemType}`)}
                  className="min-w-0 truncate rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-3 py-1.5 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 disabled:opacity-60 disabled:cursor-not-allowed"
                  value={currentWfId}
                  onChange={(e) => {
                    const updated = { ...(defaultTypeWorkflows as Record<string, string> ?? {}), [itemType]: e.target.value }
                    setSystemSetting.mutate(
                      { key: 'default_type_workflows', value: updated },
                      {
                        onSuccess: () => flashSaved(`dtw:${itemType}`),
                        onError: (err) => {
                          showNotification(getLocalizedError(err, t, 'admin.workflows.updateError'), 'error')
                        },
                      },
                    )
                  }}
                  disabled={setSystemSetting.isPending}
                >
                  {!currentWfId && <option value="">{t('admin.workflows.selectWorkflow')}</option>}
                  {workflows?.map((wf) => (
                    <option key={wf.id} value={wf.id}>{wf.name}</option>
                  ))}
                </select>
              </div>
            </div>
          )
        })}
      </div>

      {/* Workflow Editor Modal */}
      {editorOpen && (
        <SystemWorkflowEditorModal
          workflowId={editingWorkflowId}
          onClose={() => {
            setEditorOpen(false)
            setEditingWorkflowId(null)
          }}
          onSuccess={(id) => {
            flashSaved(id)
          }}
        />
      )}

      {/* View Workflow Detail Modal */}
      {viewingWorkflowId && (
        <SystemWorkflowDetailModal
          workflowId={viewingWorkflowId}
          onClose={() => setViewingWorkflowId(null)}
        />
      )}

      {/* Delete confirmation modal */}
      <Modal open={!!deleteTarget} onClose={() => setDeleteTarget(null)} title={t('workflows.deleteConfirmTitle')}>
        <p className="text-sm text-gray-600 dark:text-gray-300 mb-4">
          {t('workflows.deleteConfirmBody', { name: deleteTarget?.name })}
        </p>
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={() => setDeleteTarget(null)}>
            {t('common.cancel')}
          </Button>
          <Button variant="danger" disabled={deleteMutation.isPending} onClick={handleDelete}>
            {deleteMutation.isPending ? t('common.deleting') : t('common.delete')}
          </Button>
        </div>
      </Modal>
    </div>
  )
}

// --- Workflow Detail Modal ---

function SystemWorkflowDetailModal({
  workflowId,
  onClose,
}: {
  workflowId: string
  onClose: () => void
}) {
  const { t } = useTranslation()
  const { data: workflow, isLoading } = useWorkflow(workflowId)

  return (
    <Modal open onClose={onClose} title={workflow?.name ?? t('workflows.title')}>
      {isLoading || !workflow ? (
        <div className="flex justify-center py-8"><Spinner /></div>
      ) : (
        <div className="space-y-4">
          {workflow.description && (
            <p className="text-sm text-gray-600 dark:text-gray-300">{workflow.description}</p>
          )}

          <WorkflowAgentSettingsView
            agentMovesItems={workflow.agent_moves_items}
            mergedStatus={workflow.merged_status}
            statuses={workflow.statuses}
          />

          <div>
            <h4 className="text-sm font-medium text-gray-900 dark:text-gray-100 mb-2">{t('workflows.statuses')}</h4>
            <div className="flex flex-wrap gap-1.5">
              {workflow.statuses.map((s) => (
                <Badge key={s.name} color={CATEGORY_COLORS[s.category] ?? 'gray'}>
                  {statusText(t, s.name, s.display_name)}
                </Badge>
              ))}
            </div>
          </div>

          <div>
            <h4 className="text-sm font-medium text-gray-900 dark:text-gray-100 mb-2">{t('workflows.transitions')}</h4>
            {workflow.transitions.length === 0 ? (
              <p className="text-sm text-gray-500 dark:text-gray-400">{t('workflows.noTransitions')}</p>
            ) : (
              <div className="space-y-1">
                {workflow.transitions.map((tr) => {
                  const fromStatus = workflow.statuses.find((s) => s.name === tr.from_status)
                  const toStatus = workflow.statuses.find((s) => s.name === tr.to_status)
                  return (
                    <div key={tr.id} className="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
                      <Badge color={CATEGORY_COLORS[fromStatus?.category ?? ''] ?? 'gray'}>
                        {statusText(t, tr.from_status, fromStatus?.display_name)}
                      </Badge>
                      <ArrowRight className="h-3.5 w-3.5 text-gray-400 shrink-0" />
                      <Badge color={CATEGORY_COLORS[toStatus?.category ?? ''] ?? 'gray'}>
                        {statusText(t, tr.to_status, toStatus?.display_name)}
                      </Badge>
                      {tr.name && (
                        <span className="text-xs text-gray-400 ml-1">({tr.name})</span>
                      )}
                    </div>
                  )
                })}
              </div>
            )}
          </div>
        </div>
      )}
    </Modal>
  )
}

// --- Workflow Editor Modal ---

function SystemWorkflowEditorModal({
  workflowId,
  onClose,
  onSuccess,
}: {
  workflowId: string | null
  onClose: () => void
  onSuccess: (id: string) => void
}) {
  const { t } = useTranslation()
  const { data: existingWorkflow } = useWorkflow(workflowId ?? '')
  const { data: availableStatuses } = useSystemStatuses()
  const createMutation = useCreateSystemWorkflow()
  const updateMutation = useUpdateSystemWorkflow()

  const isEdit = !!workflowId
  const originalTransitions = useMemo(() => existingWorkflow?.transitions ?? [], [existingWorkflow])
  const { lists: actionLists, isLoading: actionsLoading } = useTransitionActionLists(
    workflowId ?? '',
    originalTransitions.map((tr) => tr.id),
  )
  const actionCounts: Record<string, number | undefined> = {}
  for (const tr of originalTransitions) actionCounts[tr.id] = actionLists[tr.id]?.length

  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [agentMovesItems, setAgentMovesItems] = useState(false)
  const [mergedStatus, setMergedStatus] = useState('')
  const [statuses, setStatuses] = useState<StatusDraft[]>([])
  const [transitions, setTransitions] = useState<TransitionDraft[]>([])
  const [initialized, setInitialized] = useState(false)
  const [validationError, setValidationError] = useState('')
  const [pendingDrops, setPendingDrops] = useState<{
    warnings: DropWarning<WorkflowTransition>[]
    input: CreateWorkflowInput
  } | null>(null)

  // Initialize from existing workflow when editing
  if (isEdit && existingWorkflow && !initialized) {
    setName(existingWorkflow.name)
    setDescription(existingWorkflow.description ?? '')
    setAgentMovesItems(existingWorkflow.agent_moves_items)
    setMergedStatus(existingWorkflow.merged_status ?? '')
    setStatuses(
      existingWorkflow.statuses.map((s) => ({
        name: s.name,
        display_name: s.display_name,
        category: s.category,
        position: s.position,
      }))
    )
    setTransitions(
      existingWorkflow.transitions.map((tr) => ({
        from_status: tr.from_status,
        to_status: tr.to_status,
        name: tr.name ?? '',
      }))
    )
    setInitialized(true)
  }

  function addTransition() {
    if (statuses.length < 2) return
    setTransitions([...transitions, { from_status: statuses[0].name, to_status: statuses[1].name, name: '' }])
  }

  function removeTransition(idx: number) {
    setTransitions(transitions.filter((_, i) => i !== idx))
  }

  function actionCountFor(draft: TransitionDraft): number {
    const original = originalTransitions.find(
      (tr) => tr.from_status === draft.from_status && tr.to_status === draft.to_status,
    )
    return original ? (actionCounts[original.id] ?? 0) : 0
  }

  function updateTransition(idx: number, field: keyof TransitionDraft, value: string) {
    setTransitions(transitions.map((tr, i) => (i === idx ? { ...tr, [field]: value } : tr)))
  }

  function handleSave() {
    setValidationError('')

    if (!name.trim()) {
      setValidationError(t('workflows.nameRequired'))
      return
    }
    if (statuses.length === 0) {
      setValidationError(t('workflows.statusRequired'))
      return
    }
    const blankName = firstBlankDisplayName(statuses)
    if (blankName) {
      setValidationError(t('workflows.displayNameRequired', { name: blankName }))
      return
    }
    const hasTodo = statuses.some((s) => s.category === 'todo')
    if (!hasTodo) {
      setValidationError(t('workflows.todoStatusRequired'))
      return
    }

    // Check for duplicate transitions
    const seenTransitions = new Set<string>()
    for (const tr of transitions) {
      const key = `${tr.from_status}->${tr.to_status}`
      if (seenTransitions.has(key)) {
        const fromLabel = statusLabel(t, tr.from_status, statuses)
        const toLabel = statusLabel(t, tr.to_status, statuses)
        setValidationError(t('workflows.duplicateTransition', { from: fromLabel, to: toLabel }))
        return
      }
      seenTransitions.add(key)
    }

    // Ensure position 0 is a todo status
    const sortedStatuses = [...statuses].sort((a, b) => a.position - b.position)
    if (sortedStatuses[0]?.category !== 'todo') {
      const todoIdx = sortedStatuses.findIndex((s) => s.category === 'todo')
      if (todoIdx > 0) {
        const [todoStatus] = sortedStatuses.splice(todoIdx, 1)
        sortedStatuses.unshift(todoStatus)
      }
    }
    const reindexedStatuses = sortedStatuses.map((s, i) => ({ ...s, position: i }))

    const input = {
      name: name.trim(),
      description: description.trim() || undefined,
      ...agentSettingsInput(agentMovesItems, mergedStatus),
      statuses: reindexedStatuses.map((s) => ({
        name: s.name,
        display_name: s.display_name.trim(),
        category: s.category,
        position: s.position,
        color: null,
      })),
      transitions: transitions.map((tr) => ({
        from_status: tr.from_status,
        to_status: tr.to_status,
        name: tr.name.trim() || null,
      })),
    }

    if (isEdit && existingWorkflow) {
      const drops = dropWarnings(existingWorkflow.transitions, transitions, actionCounts)
      if (drops.length > 0) {
        setPendingDrops({ warnings: drops, input })
        return
      }
    }

    doSave(input)
  }

  function doSave(input: CreateWorkflowInput) {
    setValidationError('')
    if (isEdit && workflowId) {
      updateMutation.mutate(
        { workflowId, input },
        {
          onSuccess: (data) => {
            onSuccess(data.id)
            onClose()
          },
          onError: (err) => {
            setValidationError(getLocalizedError(err, t, 'workflows.updateError'))
          },
        },
      )
    } else {
      createMutation.mutate(input, {
        onSuccess: (data) => {
          onSuccess(data.id)
          onClose()
        },
        onError: (err) => {
          setValidationError(getLocalizedError(err, t, 'workflows.createError'))
        },
      })
    }
  }

  const isPending = createMutation.isPending || updateMutation.isPending

  return (
    <Modal
      open
      onClose={onClose}
      onEscape={pendingDrops ? () => setPendingDrops(null) : undefined}
      title={
        pendingDrops
          ? t('admin.workflowActions.dropTitle')
          : isEdit
            ? t('workflows.editWorkflow')
            : t('workflows.createWorkflow')
      }
      className="!max-w-2xl overflow-x-hidden"
    >
      {pendingDrops ? (
        <div className="space-y-4">
          <p className="text-sm text-gray-700 dark:text-gray-300">{t('admin.workflowActions.dropBody')}</p>
          <ul className="space-y-2">
            {pendingDrops.warnings.map(({ transition, count }) => (
              <li
                key={transition.id}
                aria-label={transitionLabel(t, transition.from_status, transition.to_status, existingWorkflow?.statuses ?? [])}
                className="flex items-center justify-between gap-3 text-sm"
              >
                <TransitionBadges
                  from={transition.from_status}
                  to={transition.to_status}
                  statuses={existingWorkflow?.statuses ?? []}
                />
                <span className="text-xs text-gray-500 dark:text-gray-400">
                  {count === null
                    ? t('admin.workflowActions.dropCountUnknown')
                    : t('admin.workflowActions.count', { count })}
                </span>
              </li>
            ))}
          </ul>
          {validationError && <p className="text-sm text-red-600 dark:text-red-400">{validationError}</p>}
          <div className="flex justify-end gap-2 pt-2 border-t border-gray-200 dark:border-gray-700">
            <Button variant="secondary" onClick={() => setPendingDrops(null)} disabled={isPending}>
              {t('admin.workflowActions.dropBack')}
            </Button>
            <Button variant="danger" onClick={() => doSave(pendingDrops.input)} disabled={isPending}>
              {isPending ? t('common.saving') : t('admin.workflowActions.dropConfirm')}
            </Button>
          </div>
        </div>
      ) : (
        <div className="space-y-5">
          {/* Name */}
          <Input
            label={t('workflows.workflowName')}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder={t('workflows.namePlaceholder')}
          />

          {/* Description */}
          <div>
            <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">
              {t('common.description')}
            </label>
            <textarea
              rows={2}
              className="block w-full rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-3 py-2 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              placeholder={t('workflows.descriptionPlaceholder')}
            />
          </div>

          {/* Agent settings */}
          <WorkflowAgentSettings
            agentMovesItems={agentMovesItems}
            mergedStatus={mergedStatus}
            statuses={statuses}
            onChange={(next) => {
              setAgentMovesItems(next.agentMovesItems)
              setMergedStatus(next.mergedStatus)
            }}
          />

          {/* Status Selection */}
          <div>
            <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-2">
              {t('workflows.selectStatuses')}
            </label>
            <WorkflowStatusesEditor
              statuses={statuses}
              transitions={transitions}
              pool={availableStatuses}
              opened={existingWorkflow?.statuses ?? []}
              onChange={(next) => {
                setStatuses(next.statuses)
                setMergedStatus((merged) => keptMergedStatus(merged, next.statuses.map((s) => s.name)))
                setTransitions(next.transitions)
              }}
            />
          </div>

          {/* Transitions */}
          <div>
            <div className="flex items-center justify-between mb-2">
              <label className="block text-sm font-medium text-gray-700 dark:text-gray-300">
                {t('workflows.transitions')}
              </label>
              <Button
                variant="ghost"
                size="sm"
                onClick={addTransition}
                disabled={statuses.length < 2}
              >
                <Plus className="h-3.5 w-3.5 mr-1" />
                {t('workflows.addTransition')}
              </Button>
            </div>

            {transitions.length === 0 ? (
              <p className="text-sm text-gray-500 dark:text-gray-400">{t('workflows.noTransitionsYet')}</p>
            ) : (
              <div className="space-y-4 sm:space-y-2">
                {transitions.map((tr, idx) => (
                  // On a phone the two statuses take a line of their own, so that both can be read.
                  <div key={idx} className="flex flex-wrap items-center gap-2 sm:flex-nowrap">
                    <select
                      aria-label={t('workflows.fromStatus')}
                      className="min-w-0 flex-1 basis-[40%] sm:basis-0 rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-2 py-1.5 text-xs shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500"
                      value={tr.from_status}
                      onChange={(e) => updateTransition(idx, 'from_status', e.target.value)}
                    >
                      {statuses.map((s) => (
                        <option key={s.name} value={s.name}>{statusText(t, s.name, s.display_name)}</option>
                      ))}
                    </select>
                    <ArrowRight className="h-3.5 w-3.5 text-gray-400 shrink-0" />
                    <select
                      aria-label={t('workflows.toStatus')}
                      className="min-w-0 flex-1 basis-[40%] sm:basis-0 rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-2 py-1.5 text-xs shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500"
                      value={tr.to_status}
                      onChange={(e) => updateTransition(idx, 'to_status', e.target.value)}
                    >
                      {statuses.map((s) => (
                        <option key={s.name} value={s.name}>{statusText(t, s.name, s.display_name)}</option>
                      ))}
                    </select>
                    <input
                      type="text"
                      className="min-w-0 flex-1 basis-1/2 sm:flex-none sm:basis-auto sm:w-28 rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-2 py-1.5 text-xs shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500"
                      placeholder={t('workflows.transitionName')}
                      value={tr.name}
                      onChange={(e) => updateTransition(idx, 'name', e.target.value)}
                    />
                    {actionCountFor(tr) > 0 && (
                      <span className="inline-flex shrink-0 items-center gap-1 text-xs text-gray-500 dark:text-gray-400">
                        <Bot className="h-3.5 w-3.5" aria-hidden="true" />
                        {t('admin.workflowActions.count', { count: actionCountFor(tr) })}
                      </span>
                    )}
                    <button
                      type="button"
                      aria-label={t('common.remove')}
                      className="text-gray-400 hover:text-red-500 p-1"
                      onClick={() => removeTransition(idx)}
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>

          {/* Beside the buttons: the top of this long form is scrolled away when Save is pressed. */}
          {validationError && <p className="text-sm text-red-600 dark:text-red-400">{validationError}</p>}

          {/* Actions */}
          <div className="flex justify-end gap-2 pt-2 border-t border-gray-200 dark:border-gray-700">
            <Button variant="secondary" onClick={onClose}>
              {t('common.cancel')}
            </Button>
            <Button onClick={handleSave} disabled={isPending || (isEdit && actionsLoading)}>
              {isPending ? t('common.saving') : isEdit ? t('common.save') : t('common.create')}
            </Button>
          </div>
        </div>
      )}
    </Modal>
  )
}
