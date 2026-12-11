import { useEffect, useRef, useState } from 'react'
import { useParams, Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ArrowLeft, Sparkles } from 'lucide-react'
import { useWorkflow } from '@/hooks/useWorkflows'
import { useDockActions, useDockHalves } from '@/hooks/useDock'
import { useSkillsInEffect } from '@/hooks/useAssistantSkills'
import { useTransitionActionLists, useDeleteTransitionAction } from '@/hooks/useTransitionActions'
import { Spinner } from '@/components/ui/Spinner'
import { Modal } from '@/components/ui/Modal'
import { Button } from '@/components/ui/Button'
import { useNotification } from '@/contexts/NotificationContext'
import { getLocalizedError } from '@/utils/apiError'
import { transitionLabel } from '@/utils/workflowStatus'
import { hasAgenticWorkflowSkill, prefillText } from '@/utils/agenticWorkflowPrefill'
import type { WorkflowTransition } from '@/api/workflows'
import type { TransitionAction } from '@/api/transitionActions'
import { TransitionActionsSection } from '@/components/transitionActions/TransitionActionsSection'
import { TransitionActionFormModal } from '@/components/transitionActions/TransitionActionFormModal'

export function SystemWorkflowActionsPage() {
  const { t } = useTranslation()
  const { workflowId = '' } = useParams<{ workflowId: string }>()
  const { showNotification } = useNotification()
  const { data: workflow, isLoading } = useWorkflow(workflowId)
  const transitions = workflow?.transitions ?? []
  const { lists, failed } = useTransitionActionLists(
    workflowId,
    transitions.map((tr) => tr.id),
  )
  const deleteAction = useDeleteTransitionAction(workflowId)
  const { assistant: assistantAvailable } = useDockHalves()
  const { openWithPrefill } = useDockActions()
  const skillsQuery = useSkillsInEffect(undefined, undefined, assistantAvailable)
  const skills = skillsQuery.data
  // The assistant works on system-wide workflows only, like this page's sections.
  // The buttons wait for the skills query to settle: a click before that would
  // prefill without the /agentic-workflow token and the turn would run without
  // the skill. A failed query settles too, and the request goes bare.
  const canAsk =
    assistantAvailable &&
    workflow !== undefined &&
    !workflow.project_id &&
    (skillsQuery.isSuccess || skillsQuery.isError)
  const askAssistant = (request: string) => openWithPrefill(prefillText(request, hasAgenticWorkflowSkill(skills)))
  const [deleteTarget, setDeleteTarget] = useState<{
    transition: WorkflowTransition
    action: TransitionAction
  } | null>(null)
  const [formTarget, setFormTarget] = useState<{
    transition: WorkflowTransition
    action: TransitionAction | null
  } | null>(null)
  const [savedId, setSavedId] = useState<string | null>(null)
  const savedTimer = useRef<ReturnType<typeof setTimeout> | null>(null)

  useEffect(
    () => () => {
      if (savedTimer.current) clearTimeout(savedTimer.current)
    },
    [],
  )

  function flashSaved(actionId: string) {
    if (savedTimer.current) clearTimeout(savedTimer.current)
    setSavedId(actionId)
    savedTimer.current = setTimeout(() => setSavedId(null), 2000)
  }

  function confirmDelete() {
    if (!deleteTarget) return
    deleteAction.mutate(
      { transitionId: deleteTarget.transition.id, actionId: deleteTarget.action.id },
      {
        onSuccess: () => setDeleteTarget(null),
        onError: (err) => {
          showNotification(getLocalizedError(err, t, 'admin.workflowActions.deleteError'), 'error')
          setDeleteTarget(null)
        },
      },
    )
  }

  let body
  if (isLoading) {
    body = (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    )
  } else if (!workflow) {
    body = <p className="text-sm text-red-600 dark:text-red-400">{t('admin.workflowActions.loadError')}</p>
  } else if (workflow.project_id) {
    body = (
      <p className="text-sm text-gray-500 dark:text-gray-400">{t('admin.workflowActions.projectWorkflow')}</p>
    )
  } else if (transitions.length === 0) {
    body = (
      <div className="border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-6 text-center">
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('admin.workflowActions.noTransitions')}</p>
      </div>
    )
  } else {
    body = (
      <div className="space-y-3">
        {transitions.map((transition) => (
          <TransitionActionsSection
            key={transition.id}
            workflowId={workflowId}
            transition={transition}
            statuses={workflow.statuses}
            actions={lists[transition.id]}
            failed={failed.has(transition.id)}
            savedId={savedId}
            onAdd={(tr) => setFormTarget({ transition: tr, action: null })}
            onEdit={(tr, action) => setFormTarget({ transition: tr, action })}
            onDelete={(tr, action) => setDeleteTarget({ transition: tr, action })}
            onSaved={flashSaved}
            onDraftWithAssistant={
              canAsk
                ? (tr) =>
                    askAssistant(
                      t('admin.workflowActions.prefill.draft', {
                        transition: transitionLabel(t, tr.from_status, tr.to_status, workflow.statuses),
                      }),
                    )
                : undefined
            }
            onAskAssistant={
              canAsk
                ? (tr, action) =>
                    askAssistant(
                      t('admin.workflowActions.prefill.improve', {
                        type: t(`admin.workflowActions.types.${action.action_type}`),
                        transition: transitionLabel(t, tr.from_status, tr.to_status, workflow.statuses),
                        id: action.id,
                      }),
                    )
                : undefined
            }
          />
        ))}
      </div>
    )
  }

  return (
    <div className="max-w-3xl mx-auto space-y-6">
      <Link
        to="/admin/workflows"
        className="inline-flex items-center gap-1 text-sm text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200"
      >
        <ArrowLeft className="h-4 w-4" aria-hidden="true" />
        {t('admin.workflowActions.back')}
      </Link>
      <div className="sticky-page-header [--page-header-gap:1.5rem]">
        <div className="flex items-start justify-between gap-3">
          <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100">
            {workflow ? t('admin.workflowActions.title', { name: workflow.name }) : t('admin.workflowActions.open')}
          </h2>
          {canAsk && (
            <Button
              variant="secondary"
              size="sm"
              className="shrink-0"
              onClick={() => askAssistant(t('admin.workflowActions.prefill.suggest'))}
            >
              <Sparkles className="mr-1 h-4 w-4" aria-hidden="true" />
              {t('admin.workflowActions.suggestWorkflow')}
            </Button>
          )}
        </div>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('admin.workflowActions.description')}</p>
      </div>
      {body}
      {formTarget && workflow && (
        <TransitionActionFormModal
          workflowId={workflowId}
          transition={formTarget.transition}
          statuses={workflow.statuses}
          action={formTarget.action}
          actions={lists[formTarget.transition.id] ?? []}
          onClose={() => setFormTarget(null)}
          onSaved={(saved) => flashSaved(saved.id)}
        />
      )}
      <Modal
        open={deleteTarget !== null}
        onClose={() => setDeleteTarget(null)}
        title={t('admin.workflowActions.deleteConfirmTitle')}
      >
        {deleteTarget && workflow && (
          <p className="text-sm text-gray-600 dark:text-gray-300">
            {t('admin.workflowActions.deleteConfirmBody', {
              type: t(`admin.workflowActions.types.${deleteTarget.action.action_type}`),
              transition: transitionLabel(
                t,
                deleteTarget.transition.from_status,
                deleteTarget.transition.to_status,
                workflow.statuses,
              ),
            })}
          </p>
        )}
        <div className="mt-6 flex justify-end gap-3">
          <Button variant="secondary" onClick={() => setDeleteTarget(null)}>
            {t('common.cancel')}
          </Button>
          <Button variant="danger" onClick={confirmDelete} disabled={deleteAction.isPending}>
            {deleteAction.isPending ? t('common.deleting') : t('common.delete')}
          </Button>
        </div>
      </Modal>
    </div>
  )
}
