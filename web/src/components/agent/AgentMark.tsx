import { createElement, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { AssistantAgentRef } from '@/api/assistantTypes'
import { agentIcon, agentLabel } from '@/utils/agentIcons'

/** An agent's icon and name in a row, as its dock tab draws them; `className` adds the caller's text size, colour and pill. The name is a span of its own. */
export function AgentMark({ agent, className = '' }: { agent: AssistantAgentRef; className?: string }): ReactElement {
  const { t } = useTranslation()
  return (
    <span className={`flex items-center gap-1 ${className}`.trim()}>
      {/* createElement, not <Icon />: the icon is a lookup's result, which the compiler lint takes for a component made during render. */}
      {createElement(agentIcon(agent.icon), { className: 'h-3.5 w-3.5 shrink-0', 'aria-hidden': true })}
      <span>{agentLabel(agent, t('assistant.title'))}</span>
    </span>
  )
}
