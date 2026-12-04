import { useTranslation } from 'react-i18next'
import { Check } from 'lucide-react'
import { Badge } from '@/components/ui/Badge'
import type { TransitionAction } from '@/api/transitionActions'

interface TransitionActionRowProps {
  action: TransitionAction
  index: number
  saved: boolean
}

export function TransitionActionRow({ action, index, saved }: TransitionActionRowProps) {
  const { t } = useTranslation()
  const firstLine = action.prompt?.split('\n')[0] ?? ''
  const fieldCount = action.context_fields.length

  return (
    <li className={`flex items-center gap-3 p-3 ${action.enabled ? '' : 'opacity-60'}`}>
      <span className="w-5 shrink-0 text-xs text-gray-400 dark:text-gray-500 tabular-nums">{index + 1}</span>
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className="text-sm font-medium text-gray-900 dark:text-gray-100">
            {t(`admin.workflowActions.types.${action.action_type}`)}
          </span>
          <Badge>{t(`admin.workflowActions.policies.${action.session_policy}`)}</Badge>
          {!action.enabled && <Badge color="yellow">{t('admin.workflowActions.off')}</Badge>}
        </div>
        <p className="mt-0.5 truncate text-xs text-gray-500 dark:text-gray-400">
          {firstLine || t('admin.workflowActions.noPrompt')}
        </p>
        {(fieldCount > 0 || action.post_output_as_comment) && (
          <p className="mt-0.5 text-xs text-gray-400 dark:text-gray-500">
            {fieldCount > 0 && t('admin.workflowActions.fieldCount', { count: fieldCount })}
            {fieldCount > 0 && action.post_output_as_comment && ' · '}
            {action.post_output_as_comment && t('admin.workflowActions.postsComment')}
          </p>
        )}
      </div>
      {saved && <Check className="h-5 w-5 shrink-0 text-green-500 animate-[pulse_0.6s_ease-in-out_2]" />}
    </li>
  )
}
