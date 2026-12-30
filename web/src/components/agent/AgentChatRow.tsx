import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import type { AssistantTab } from '@/api/assistantTypes'
import { AgentMark } from '@/components/agent/AgentMark'
import { AgentOpenItemLink } from '@/components/agent/AgentOpenItemLink'
import { ITEM_CELL, WIDE_CELL } from '@/components/agent/styles'
import { NamespaceBadge } from '@/components/NamespaceBadge'
import { Badge } from '@/components/ui/Badge'
import { Tooltip } from '@/components/ui/Tooltip'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useDockActions } from '@/hooks/useDock'
import { isPlainClick } from '@/utils/agentDock'
import { chatMeaning, chatState, chatWord, MEANING_COLOR } from '@/utils/agentStatus'
import { formatRelativeTime } from '@/utils/duration'
import { workspacePath } from '@/utils/agentWorkspace'
import { dockItemOf } from '@/utils/dock'
import { itemPath } from '@/utils/globalView'

const TD_CLASS = 'px-3 py-3 text-sm align-top'

/**
 * One agent chat in the Agents pages' table, drawn in the loom rows' six columns. `global` draws the
 * item as the global page does, with its namespace; the project page shows the display ID and title.
 */
export function AgentChatRow({ tab, global }: { tab: AssistantTab; global: boolean }) {
  const { t, i18n } = useTranslation()
  const { namespaces } = useNamespaceContext()
  const { showChat } = useDockActions()
  const item = tab.item
  if (!item) return null
  const dockItem = dockItemOf(item)
  const state = chatState(tab)
  const namespace = namespaces.find((ns) => ns.slug === item.namespace)
  return (
    <tr data-testid="agent-chat-row" className="bg-white dark:bg-gray-900">
      <td className={`${TD_CLASS} ${ITEM_CELL}`}>
        <div className="flex min-w-0 items-start gap-1">
          <Link
            to={workspacePath(dockItem)}
            onClick={(e) => { if (isPlainClick(e)) showChat(dockItem, tab.agent.key) }}
            className="block min-w-0 space-y-0.5 text-gray-900 hover:text-indigo-600 dark:text-gray-100 dark:hover:text-indigo-400"
          >
            {global ? (
              namespace ? (
                <NamespaceBadge slug={namespace.slug} name={namespace.display_name} icon={namespace.icon} color={namespace.color} displayId={item.display_id} />
              ) : (
                <span className="block text-gray-500 dark:text-gray-400">{item.namespace} · {item.display_id}</span>
              )
            ) : (
              <span className="flex min-w-0 flex-col md:flex-row md:gap-2">
                <span className="shrink-0 font-mono text-gray-500 dark:text-gray-400">{item.display_id}</span>
                <span className="break-words md:truncate">{item.title}</span>
              </span>
            )}
            {global && <span className="block break-words md:truncate">{item.title}</span>}
            <AgentMark agent={tab.agent} className="text-xs text-gray-500 dark:text-gray-400" />
          </Link>
          <AgentOpenItemLink to={itemPath(item.namespace, item.project_key, item.number)} displayId={item.display_id} />
        </div>
      </td>
      <td className={`${TD_CLASS} ${WIDE_CELL} text-gray-700 dark:text-gray-300`}>—</td>
      <td className={`${TD_CLASS} whitespace-nowrap`}>
        <Badge color={MEANING_COLOR[chatMeaning(tab)]}>{chatWord(tab, t)}</Badge>
        {(state === 'needs_you' || state === 'approval') && tab.attention?.gist && (
          <p className="mt-1 whitespace-normal text-xs text-gray-500 dark:text-gray-400">{tab.attention.gist}</p>
        )}
      </td>
      <td className={`${TD_CLASS} ${WIDE_CELL} whitespace-nowrap text-gray-700 dark:text-gray-300`}>
        <Tooltip content={new Date(tab.created_at).toLocaleString(i18n.language)}>
          <span className="cursor-default">{formatRelativeTime(tab.created_at)}</span>
        </Tooltip>
      </td>
      <td className={`${TD_CLASS} ${WIDE_CELL} text-gray-700 dark:text-gray-300`}>—</td>
      {/* No close control: a chat closes from the dock's list. */}
      <td className={`${TD_CLASS} ${WIDE_CELL}`} />
    </tr>
  )
}
