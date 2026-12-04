import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronRight } from 'lucide-react'
import { Spinner } from '@/components/ui/Spinner'
import type { WorkflowStatus, WorkflowTransition } from '@/api/workflows'
import type { TransitionAction } from '@/api/transitionActions'
import { transitionLabel } from '@/utils/workflowStatus'
import { TransitionBadges } from './TransitionBadges'
import { TransitionActionRow } from './TransitionActionRow'

interface TransitionActionsSectionProps {
  workflowId: string
  transition: WorkflowTransition
  statuses: readonly WorkflowStatus[]
  actions: TransitionAction[] | undefined
  failed: boolean
  savedId: string | null
}

export function TransitionActionsSection({
  transition,
  statuses,
  actions,
  failed,
  savedId,
}: TransitionActionsSectionProps) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const sorted = actions ? [...actions].sort((a, b) => a.position - b.position) : []

  return (
    <section
      aria-label={transitionLabel(t, transition.from_status, transition.to_status, statuses)}
      className="border border-gray-200 dark:border-gray-700 rounded-lg"
    >
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
        className="flex w-full items-center gap-3 p-4 text-left"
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
                <TransitionActionRow key={action.id} action={action} index={i} saved={savedId === action.id} />
              ))}
            </ul>
          ) : (
            !failed && actions && (
              <p className="p-4 text-sm text-gray-500 dark:text-gray-400">{t('admin.workflowActions.noActions')}</p>
            )
          )}
        </div>
      )}
    </section>
  )
}
