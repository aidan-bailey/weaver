import { useParams, Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ArrowLeft } from 'lucide-react'
import { useWorkflow } from '@/hooks/useWorkflows'
import { useTransitionActionLists } from '@/hooks/useTransitionActions'
import { Spinner } from '@/components/ui/Spinner'
import { TransitionActionsSection } from '@/components/transitionActions/TransitionActionsSection'

export function SystemWorkflowActionsPage() {
  const { t } = useTranslation()
  const { workflowId = '' } = useParams<{ workflowId: string }>()
  const { data: workflow, isLoading, isError } = useWorkflow(workflowId)
  const transitions = workflow?.transitions ?? []
  const { lists, failed } = useTransitionActionLists(
    workflowId,
    transitions.map((tr) => tr.id),
  )

  let body
  if (isLoading) {
    body = (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    )
  } else if (isError || !workflow) {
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
            savedId={null}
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
        <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100">
          {workflow ? t('admin.workflowActions.title', { name: workflow.name }) : t('admin.workflowActions.open')}
        </h2>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('admin.workflowActions.description')}</p>
      </div>
      {body}
    </div>
  )
}
