import { useId } from 'react'
import { useTranslation } from 'react-i18next'
import { Check } from 'lucide-react'
import { Badge } from '@/components/ui/Badge'
import { Select } from '@/components/ui/Select'
import { Toggle } from '@/components/ui/Toggle'
import { CATEGORY_COLORS, statusText } from '@/utils/workflowStatus'

interface WorkflowAgentSettingsProps {
  agentMovesItems: boolean
  /** The status key a merged pull request moves its items to; '' for none. */
  mergedStatus: string
  /** The form's statuses, in order. */
  statuses: { name: string; display_name: string }[]
  onChange: (next: { agentMovesItems: boolean; mergedStatus: string }) => void
}

/**
 * The two agent settings of a workflow editor: whether agent sessions move its items, and the status a merged
 * pull request moves them to. Both editors (system and project) render it under the description.
 */
export function WorkflowAgentSettings({ agentMovesItems, mergedStatus, statuses, onChange }: WorkflowAgentSettingsProps) {
  const { t } = useTranslation()
  const hintId = useId()
  const mergedId = useId()
  return (
    <div className="space-y-4">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <span className="block text-sm font-medium text-gray-700 dark:text-gray-300">{t('workflows.agentMovesItems')}</span>
          <p id={hintId} className="mt-0.5 text-xs text-gray-500 dark:text-gray-400">
            {t('workflows.agentMovesItemsHint')}
          </p>
        </div>
        <Toggle
          enabled={agentMovesItems}
          onChange={(enabled) => onChange({ agentMovesItems: enabled, mergedStatus })}
          label={t('workflows.agentMovesItems')}
          describedBy={hintId}
          testId="workflow-agent-moves-items"
        />
      </div>
      <Select
        id={mergedId}
        label={t('workflows.mergedStatus')}
        value={mergedStatus}
        data-testid="workflow-merged-status"
        onChange={(e) => onChange({ agentMovesItems, mergedStatus: e.target.value })}
      >
        <option value="">{t('workflows.mergedStatusNone')}</option>
        {/* A stored status the form no longer lists stays selectable, marked, so the admin sees what a save would send. */}
        {mergedStatus !== '' && !statuses.some((s) => s.name === mergedStatus) && (
          <option value={mergedStatus}>{t('workflows.mergedStatusUnknown', { status: mergedStatus })}</option>
        )}
        {statuses.map((s) => (
          <option key={s.name} value={s.name}>
            {statusText(t, s.name, s.display_name)}
          </option>
        ))}
      </Select>
    </div>
  )
}

interface WorkflowAgentSettingsViewProps {
  agentMovesItems: boolean
  mergedStatus: string | null
  statuses: { name: string; display_name: string; category: string }[]
}

/**
 * The two settings as a detail view shows them, read-only: a line for each one that is set, and nothing when
 * neither is.
 */
export function WorkflowAgentSettingsView({ agentMovesItems, mergedStatus, statuses }: WorkflowAgentSettingsViewProps) {
  const { t } = useTranslation()
  if (!agentMovesItems && !mergedStatus) return null
  const merged = mergedStatus ? statuses.find((s) => s.name === mergedStatus) : undefined
  return (
    <div className="space-y-1.5 text-sm text-gray-700 dark:text-gray-300" data-testid="workflow-agent-settings">
      {agentMovesItems && (
        <p className="flex items-center gap-1.5" data-testid="workflow-detail-agent-moves-items">
          <Check className="h-4 w-4 text-green-500 shrink-0" aria-hidden="true" />
          {t('workflows.agentMovesItems')}
        </p>
      )}
      {mergedStatus && (
        <p className="flex flex-wrap items-center gap-1.5" data-testid="workflow-detail-merged-status">
          {t('workflows.mergedStatus')}
          <Badge color={CATEGORY_COLORS[merged?.category ?? ''] ?? 'gray'}>{statusText(t, mergedStatus, merged?.display_name)}</Badge>
        </p>
      )}
    </div>
  )
}
