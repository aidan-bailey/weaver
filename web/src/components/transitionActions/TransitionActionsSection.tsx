import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronRight, Plus, Sparkles } from 'lucide-react'
import { Spinner } from '@/components/ui/Spinner'
import { Button } from '@/components/ui/Button'
import type { WorkflowStatus, WorkflowTransition } from '@/api/workflows'
import type { TransitionAction } from '@/api/transitionActions'
import { transitionLabel } from '@/utils/workflowStatus'
import { moveId } from '@/utils/transitionActions'
import { getLocalizedError } from '@/utils/apiError'
import { useNotification } from '@/contexts/NotificationContext'
import {
  useReorderTransitionActions,
  useTransitionActionOptions,
  useUpdateTransitionAction,
} from '@/hooks/useTransitionActions'
import { TransitionBadges } from './TransitionBadges'
import { TransitionActionRow } from './TransitionActionRow'

interface TransitionActionsSectionProps {
  workflowId: string
  transition: WorkflowTransition
  statuses: readonly WorkflowStatus[]
  actions: TransitionAction[] | undefined
  failed: boolean
  savedId: string | null
  onAdd: (transition: WorkflowTransition) => void
  onEdit: (transition: WorkflowTransition, action: TransitionAction) => void
  onDelete: (transition: WorkflowTransition, action: TransitionAction) => void
  onSaved: (actionId: string) => void
  /** Opens the assistant to draft this transition's first action; the button shows only when given and the transition has no actions. */
  onDraftWithAssistant?: (transition: WorkflowTransition) => void
  /** Opens the assistant with a request about one action; each row's button shows only when given. */
  onAskAssistant?: (transition: WorkflowTransition, action: TransitionAction) => void
}

export function TransitionActionsSection({
  workflowId,
  transition,
  statuses,
  actions,
  failed,
  savedId,
  onAdd,
  onEdit,
  onDelete,
  onSaved,
  onDraftWithAssistant,
  onAskAssistant,
}: TransitionActionsSectionProps) {
  const { t } = useTranslation()
  const { showNotification } = useNotification()
  const [open, setOpen] = useState(false)
  const sorted = actions ? [...actions].sort((a, b) => a.position - b.position) : []
  const update = useUpdateTransitionAction(workflowId)
  const reorder = useReorderTransitionActions(workflowId)
  const options = useTransitionActionOptions().data
  const agentNames = new Map((options?.agents ?? []).map((a) => [a.key, a.name]))
  const sessionAgentNames = new Map((options?.session_agents ?? []).map((a) => [a.key, a.name]))

  function move(action: TransitionAction, index: number, delta: -1 | 1) {
    reorder.mutate(
      { transitionId: transition.id, actionIds: moveId(sorted.map((a) => a.id), index, delta) },
      {
        onSuccess: () => onSaved(action.id),
        onError: (err) => showNotification(getLocalizedError(err, t, 'admin.workflowActions.reorderError'), 'error'),
      },
    )
  }

  function toggle(action: TransitionAction, enabled: boolean) {
    update.mutate(
      { transitionId: transition.id, actionId: action.id, patch: { enabled } },
      {
        onSuccess: () => onSaved(action.id),
        onError: (err) => showNotification(getLocalizedError(err, t, 'admin.workflowActions.updateError'), 'error'),
      },
    )
  }

  return (
    <section
      aria-label={transitionLabel(t, transition.from_status, transition.to_status, statuses)}
      className="border border-gray-200 dark:border-gray-700 rounded-lg"
    >
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="flex w-full items-center gap-3 p-4 text-start"
      >
        <ChevronRight
          className={`h-4 w-4 shrink-0 text-gray-400 transition-transform ${open ? 'rotate-90' : ''}`}
          aria-hidden="true"
        />
        <TransitionBadges from={transition.from_status} to={transition.to_status} statuses={statuses} />
        {transition.name && (
          <span className="min-w-0 truncate text-sm text-gray-500 dark:text-gray-400">{transition.name}</span>
        )}
        <span className="ml-auto shrink-0 text-xs text-gray-500 dark:text-gray-400">
          {failed ? (
            t('admin.workflowActions.loadActionsError')
          ) : actions ? (
            t('admin.workflowActions.count', { count: actions.length })
          ) : (
            <Spinner size="sm" />
          )}
        </span>
      </button>
      {open && (
        <div className="border-t border-gray-200 dark:border-gray-700">
          {sorted.length > 0 ? (
            <ul className="divide-y divide-gray-200 dark:divide-gray-700">
              {sorted.map((action, i) => (
                <TransitionActionRow
                  key={action.id}
                  action={action}
                  agentName={
                    action.agent
                      ? ((action.action_type === 'start_session' ? sessionAgentNames : agentNames).get(action.agent) ??
                        action.agent)
                      : undefined
                  }
                  index={i}
                  saved={savedId === action.id}
                  isFirst={i === 0}
                  isLast={i === sorted.length - 1}
                  busy={reorder.isPending}
                  onMove={(delta) => move(action, i, delta)}
                  onToggle={(enabled) => toggle(action, enabled)}
                  onEdit={() => onEdit(transition, action)}
                  onDelete={() => onDelete(transition, action)}
                  onAskAssistant={onAskAssistant && (() => onAskAssistant(transition, action))}
                />
              ))}
            </ul>
          ) : failed ? (
            <p className="p-4 text-sm text-red-600 dark:text-red-400">{t('admin.workflowActions.loadActionsError')}</p>
          ) : (
            actions && (
              <p className="p-4 text-sm text-gray-500 dark:text-gray-400">{t('admin.workflowActions.noActions')}</p>
            )
          )}
          {!failed && actions && (
            <div
              className={`flex flex-wrap items-center gap-2 p-3 ${sorted.length > 0 ? 'border-t border-gray-200 dark:border-gray-700' : ''}`}
            >
              <Button variant="secondary" size="sm" onClick={() => onAdd(transition)}>
                <Plus className="mr-1 h-4 w-4" aria-hidden="true" />
                {t('admin.workflowActions.addAction')}
              </Button>
              {onDraftWithAssistant && sorted.length === 0 && (
                <Button variant="secondary" size="sm" onClick={() => onDraftWithAssistant(transition)}>
                  <Sparkles className="mr-1 h-4 w-4" aria-hidden="true" />
                  {t('admin.workflowActions.draftWithAssistant')}
                </Button>
              )}
            </div>
          )}
        </div>
      )}
    </section>
  )
}
