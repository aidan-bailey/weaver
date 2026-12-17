import { useTranslation } from 'react-i18next'
import { Check, ChevronDown, ChevronUp, Pencil, Sparkles, Trash2 } from 'lucide-react'
import { Badge } from '@/components/ui/Badge'
import { Toggle } from '@/components/ui/Toggle'
import { Tooltip } from '@/components/ui/Tooltip'
import type { TransitionAction } from '@/api/transitionActions'
import { promptSummary, usesSession } from '@/utils/transitionActions'

interface TransitionActionRowProps {
  action: TransitionAction
  /** The agent's display name for a run_agent or start_session action; the row falls back to the agent's key. */
  agentName?: string
  index: number
  saved: boolean
  isFirst: boolean
  isLast: boolean
  /** A reorder is in flight: the order buttons wait for it. */
  busy: boolean
  onMove: (delta: -1 | 1) => void
  onToggle: (enabled: boolean) => void
  onEdit: () => void
  onDelete: () => void
  /** Opens the assistant with a request about this action; the button shows only when given. */
  onAskAssistant?: () => void
}

const iconButton =
  'rounded-md p-1.5 text-gray-500 hover:bg-gray-100 hover:text-gray-700 dark:text-gray-400 dark:hover:bg-gray-700 dark:hover:text-gray-200 disabled:opacity-40 disabled:cursor-not-allowed disabled:hover:bg-transparent focus:outline-none focus:ring-2 focus:ring-indigo-500'

export function TransitionActionRow({
  action,
  agentName,
  index,
  saved,
  isFirst,
  isLast,
  busy,
  onMove,
  onToggle,
  onEdit,
  onDelete,
  onAskAssistant,
}: TransitionActionRowProps) {
  const { t } = useTranslation()
  const summary = promptSummary(action.prompt)
  const fieldCount = action.context_fields.length

  return (
    <li className={`flex items-center gap-3 p-3 ${action.enabled ? '' : 'opacity-60'}`}>
      <span className="w-5 shrink-0 text-xs text-gray-400 dark:text-gray-500 tabular-nums">{index + 1}</span>
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className="text-sm font-medium text-gray-900 dark:text-gray-100">
            {t(`admin.workflowActions.types.${action.action_type}`)}
          </span>
          {usesSession(action.action_type) ? (
            <Badge>{t(`admin.workflowActions.policies.${action.session_policy}`)}</Badge>
          ) : (
            <Badge>{agentName ?? action.agent}</Badge>
          )}
          {action.action_type === 'start_session' && action.agent && <Badge>{agentName ?? action.agent}</Badge>}
          {action.skill_name && (
            <Badge>
              <span className="font-mono">/{action.skill_name}</span>
            </Badge>
          )}
          {action.continue_branch && <Badge>{t('admin.workflowActions.continueBranchBadge')}</Badge>}
          {action.allow_home_repo && <Badge>{t('admin.workflowActions.homeRepoBadge')}</Badge>}
          {!action.enabled && <Badge color="yellow">{t('admin.workflowActions.off')}</Badge>}
        </div>
        {/* A skill with no prompt still runs its skill: "No prompt" there would read as nothing to run. */}
        {(summary || !action.skill_name) && (
          <p className="mt-0.5 truncate text-xs text-gray-500 dark:text-gray-400">
            {summary || t('admin.workflowActions.noPrompt')}
          </p>
        )}
        {(fieldCount > 0 || action.post_output_as_comment) && (
          <p className="mt-0.5 text-xs text-gray-400 dark:text-gray-500">
            {fieldCount > 0 && t('admin.workflowActions.fieldCount', { count: fieldCount })}
            {fieldCount > 0 && action.post_output_as_comment && ' · '}
            {action.post_output_as_comment && t('admin.workflowActions.postsComment')}
          </p>
        )}
      </div>
      {saved && <Check className="h-5 w-5 shrink-0 text-green-500 animate-[pulse_0.6s_ease-in-out_2]" />}
      <div className="flex shrink-0 items-center gap-1">
        <Tooltip content={t('admin.workflowActions.moveUp')}>
          <button
            type="button"
            aria-label={t('admin.workflowActions.moveUp')}
            disabled={isFirst || busy}
            onClick={() => onMove(-1)}
            className={iconButton}
          >
            <ChevronUp className="h-4 w-4" aria-hidden="true" />
          </button>
        </Tooltip>
        <Tooltip content={t('admin.workflowActions.moveDown')}>
          <button
            type="button"
            aria-label={t('admin.workflowActions.moveDown')}
            disabled={isLast || busy}
            onClick={() => onMove(1)}
            className={iconButton}
          >
            <ChevronDown className="h-4 w-4" aria-hidden="true" />
          </button>
        </Tooltip>
        <Toggle enabled={action.enabled} onChange={onToggle} label={t('admin.workflowActions.enabled')} />
        {onAskAssistant && (
          <Tooltip content={t('admin.workflowActions.askAssistant')}>
            <button
              type="button"
              aria-label={t('admin.workflowActions.askAssistant')}
              onClick={onAskAssistant}
              className={iconButton}
            >
              <Sparkles className="h-4 w-4" aria-hidden="true" />
            </button>
          </Tooltip>
        )}
        <Tooltip content={t('admin.workflowActions.edit')}>
          <button
            type="button"
            aria-label={t('admin.workflowActions.edit')}
            onClick={onEdit}
            className={iconButton}
          >
            <Pencil className="h-4 w-4" aria-hidden="true" />
          </button>
        </Tooltip>
        <Tooltip content={t('admin.workflowActions.delete')}>
          <button
            type="button"
            aria-label={t('admin.workflowActions.delete')}
            onClick={onDelete}
            className="rounded-md p-1.5 text-red-500 hover:bg-red-50 hover:text-red-700 dark:text-red-400 dark:hover:bg-red-900/20 dark:hover:text-red-300 focus:outline-none focus:ring-2 focus:ring-red-500"
          >
            <Trash2 className="h-4 w-4" aria-hidden="true" />
          </button>
        </Tooltip>
      </div>
    </li>
  )
}
