import { useId, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Bot, Sparkles } from 'lucide-react'
import { AGENT_DOT } from '@/components/agent/styles'
import { AGENT_BADGE_COLOR, type AgentBadge } from '@/utils/agentSession'
import type { DockView } from '@/utils/assistantTabs'

interface DockSwitchProps {
  /** The view the dock shows. */
  view: DockView
  onChoose: (view: DockView) => void
  /** The item's agent's status, for the Agent side's dot; null with no active agent. */
  badge: AgentBadge | null
}

function sideClass(pressed: boolean): string {
  return `flex items-center gap-1.5 rounded-md px-2.5 py-1 text-xs font-medium ${
    pressed
      ? 'bg-indigo-50 text-indigo-700 ring-1 ring-indigo-300 dark:bg-indigo-900/30 dark:text-indigo-300 dark:ring-indigo-700'
      : 'text-gray-600 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800'
  }`
}

/**
 * The item view's Assistant/Agent switch, under the top line. The Agent side carries a dot in the
 * agent's status colour; its status is a description, so the button's name stays "Agent".
 */
export function DockSwitch({ view, onChoose, badge }: DockSwitchProps): ReactElement {
  const { t } = useTranslation()
  const statusId = useId()
  return (
    <div
      role="group"
      aria-label={t('dock.switch.label')}
      data-testid="dock-switch"
      className="flex items-center gap-1 border-b border-gray-200 px-3 py-1.5 dark:border-gray-700"
    >
      <button type="button" aria-pressed={view === 'assistant'} onClick={() => onChoose('assistant')} className={sideClass(view === 'assistant')}>
        <Sparkles className="h-3.5 w-3.5" aria-hidden />
        {t('assistant.title')}
      </button>
      <button
        type="button"
        aria-pressed={view === 'agent'}
        aria-describedby={badge ? statusId : undefined}
        onClick={() => onChoose('agent')}
        className={sideClass(view === 'agent')}
      >
        <Bot className="h-3.5 w-3.5" aria-hidden />
        {t('dock.switch.agent')}
        {badge && <span aria-hidden className={`h-2 w-2 rounded-full ${AGENT_DOT[AGENT_BADGE_COLOR[badge]]}`} />}
      </button>
      {badge && (
        <span id={statusId} className="sr-only">
          {t(`agent.status.${badge}`)}
        </span>
      )}
    </div>
  )
}
