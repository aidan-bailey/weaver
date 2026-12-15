import { createElement } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import type { AssistantTab } from '@/api/assistantTypes'
import { NamespaceBadge } from '@/components/NamespaceBadge'
import { Badge } from '@/components/ui/Badge'
import { Tooltip } from '@/components/ui/Tooltip'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { agentIcon, agentLabel } from '@/utils/agentIcons'
import { AGENT_CHAT_COLOR, AGENT_CHAT_LABEL, agentChatStatus } from '@/utils/agentChats'
import { formatRelativeTime } from '@/utils/duration'
import { itemChatPath } from '@/utils/needsYou'

const TD_CLASS = 'px-3 py-3 text-sm align-top'

/**
 * One agent chat in the Agents pages' table, drawn in the loom rows' five columns. `global` draws the
 * item as the global page does, with its namespace; the project page shows the display ID and title.
 */
export function AgentChatRow({ tab, global }: { tab: AssistantTab; global: boolean }) {
  const { t, i18n } = useTranslation()
  const { namespaces } = useNamespaceContext()
  const item = tab.item
  if (!item) return null
  const status = agentChatStatus(tab)
  const namespace = namespaces.find((ns) => ns.slug === item.namespace)
  return (
    <tr data-testid="agent-chat-row" className="bg-white dark:bg-gray-900">
      <td className={TD_CLASS}>
        <Link
          to={itemChatPath(item.namespace, item.project_key, item.number, tab.agent.key)}
          className="block min-w-0 space-y-0.5 text-gray-900 hover:text-indigo-600 dark:text-gray-100 dark:hover:text-indigo-400"
        >
          {global ? (
            namespace ? (
              <NamespaceBadge slug={namespace.slug} name={namespace.display_name} icon={namespace.icon} color={namespace.color} displayId={item.display_id} />
            ) : (
              <span className="block text-gray-500 dark:text-gray-400">{item.namespace} · {item.display_id}</span>
            )
          ) : (
            <span className="flex min-w-0 gap-2">
              <span className="shrink-0 font-mono text-gray-500 dark:text-gray-400">{item.display_id}</span>
              <span className="truncate">{item.title}</span>
            </span>
          )}
          {global && <span className="block truncate">{item.title}</span>}
          <span className="flex items-center gap-1 text-xs text-gray-500 dark:text-gray-400">
            {createElement(agentIcon(tab.agent.icon), { className: 'h-3 w-3 shrink-0', 'aria-hidden': true })}
            {agentLabel(tab.agent, t('assistant.title'))}
          </span>
        </Link>
      </td>
      <td className={`${TD_CLASS} text-gray-700 dark:text-gray-300`}>—</td>
      <td className={TD_CLASS}>
        <Badge color={AGENT_CHAT_COLOR[status]}>{t(AGENT_CHAT_LABEL[status])}</Badge>
        {status === 'needs_you' && tab.attention?.gist && (
          <p className="mt-1 text-xs text-gray-500 dark:text-gray-400">{tab.attention.gist}</p>
        )}
      </td>
      <td className={`${TD_CLASS} text-gray-700 dark:text-gray-300`}>
        <Tooltip content={new Date(tab.created_at).toLocaleString(i18n.language)}>
          <span className="cursor-default">{formatRelativeTime(tab.created_at)}</span>
        </Tooltip>
      </td>
      <td className={`${TD_CLASS} text-gray-700 dark:text-gray-300`}>—</td>
    </tr>
  )
}
