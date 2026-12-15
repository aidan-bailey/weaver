import { createElement, type ReactElement } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import type { MyAgentSession } from '@/api/agentSessions'
import type { AssistantTab } from '@/api/assistantTypes'
import { NamespaceBadge } from '@/components/NamespaceBadge'
import { Spinner } from '@/components/ui/Spinner'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useDockActions } from '@/hooks/useDock'
import { AGENT_CHAT_COLOR, AGENT_CHAT_LABEL, agentChatStatus } from '@/utils/agentChats'
import { spansNamespaces, type DockItem } from '@/utils/agentDock'
import { agentIcon, agentLabel } from '@/utils/agentIcons'
import { AGENT_BADGE_COLOR, agentBadge } from '@/utils/agentSession'
import { currentEntryKey, railEntries, workspacePath } from '@/utils/agentWorkspace'
import { getLocalizedError } from '@/utils/apiError'
import { AGENT_DOT, BORDER, ERROR_TEXT, MUTED } from './styles'

interface AgentRailProps {
  /** The user's agents in the order to list them; undefined while they load. */
  rows: MyAgentSession[] | undefined
  /** The user's agent chats in the order to list them; undefined while they load. */
  chats: AssistantTab[] | undefined
  /** Whether loom's list is on: it picks the empty text, and a rail without it says no chats are open. */
  loom: boolean
  /** The loom list's load error, shown above the entries, or alone while there are none. */
  error: unknown
  /** The item the workspace shows; its row is marked current. */
  current: DockItem | null
  /** The page sets the rail's width and its visibility on a narrow screen. */
  className?: string
}

/** The user's agents (loom sessions and agent chats) as a column of rows, each linking to the workspace with that item selected. */
export function AgentRail({ rows, chats, loom, error, current, className = '' }: AgentRailProps): ReactElement {
  const { t } = useTranslation()
  const { namespaces } = useNamespaceContext()
  const { showChat } = useDockActions()
  const entries = railEntries(rows ?? [], chats ?? [])
  const currentKey = currentEntryKey(entries, current)
  const labelled = spansNamespaces(entries.map((e) => ({ namespace_slug: e.item.namespace })))
  const yourAgents = t('agentDock.yourAgents')
  const loading = (rows === undefined && !error) || chats === undefined
  const loomError = !rows && !!error
  const errorLine = (
    <p className={`px-3 py-2 text-sm ${ERROR_TEXT}`} role="alert">
      {getLocalizedError(error, t, 'agentDock.loadFailed')}
    </p>
  )

  return (
    <nav aria-label={yourAgents} className={`min-h-0 flex-col ${BORDER} ${className}`}>
      <h2 className="px-3 pb-2 text-sm font-semibold text-gray-900 dark:text-gray-100">{yourAgents}</h2>
      {entries.length === 0 ? (
        loading ? (
          <div className="flex justify-center py-4">
            <Spinner />
          </div>
        ) : loomError ? (
          errorLine
        ) : (
          <p className={`px-3 py-2 text-sm ${MUTED}`}>{t(loom ? 'agentDock.empty' : 'agentWorkspace.noChats')}</p>
        )
      ) : (
        <>
          {loomError && errorLine}
          <ul className="min-h-0 flex-1 space-y-1 overflow-y-auto overscroll-contain">
            {entries.map((entry) => {
              const isCurrent = entry.key === currentKey
              const linkClass = `block space-y-0.5 rounded-md px-3 py-2 text-sm ${
                isCurrent
                  ? 'bg-indigo-50 text-indigo-700 ring-1 ring-indigo-300 dark:bg-indigo-900/30 dark:text-indigo-300 dark:ring-indigo-700'
                  : 'text-gray-700 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800'
              }`
              if (entry.kind === 'chat') {
                const { tab } = entry
                const item = tab.item!
                const status = agentChatStatus(tab)
                const namespace = namespaces.find((ns) => ns.slug === item.namespace)
                return (
                  <li key={entry.key}>
                    <Link
                      to={workspacePath(entry.item)}
                      onClick={() => showChat(entry.item, tab.agent.key)}
                      aria-current={isCurrent ? 'true' : undefined}
                      data-testid="agent-workspace-chat-row"
                      className={linkClass}
                    >
                      <span className="flex items-center gap-1.5 text-xs">
                        <span aria-hidden className={`h-2 w-2 shrink-0 rounded-full ${AGENT_DOT[AGENT_CHAT_COLOR[status]]}`} />
                        <span className="font-mono font-medium">{item.display_id}</span>
                        <span className={MUTED}>{t(AGENT_CHAT_LABEL[status])}</span>
                      </span>
                      <span className="line-clamp-2 block break-words font-medium">{item.title}</span>
                      <span className={`flex items-center gap-1 text-xs ${MUTED}`}>
                        {createElement(agentIcon(tab.agent.icon), { className: 'h-3 w-3 shrink-0', 'aria-hidden': true })}
                        {agentLabel(tab.agent, t('assistant.title'))}
                      </span>
                      {status === 'needs_you' && tab.attention?.gist && (
                        <span className={`line-clamp-2 block break-words text-xs ${MUTED}`}>{tab.attention.gist}</span>
                      )}
                      {labelled &&
                        (namespace ? (
                          <NamespaceBadge slug={namespace.slug} name={namespace.display_name} icon={namespace.icon} color={namespace.color} />
                        ) : (
                          <span className={`block truncate text-xs ${MUTED}`}>{item.namespace}</span>
                        ))}
                    </Link>
                  </li>
                )
              }
              const { row } = entry
              const badge = agentBadge(row)
              const namespace = namespaces.find((ns) => ns.slug === row.namespace_slug)
              return (
                <li key={row.id}>
                  <Link
                    to={workspacePath(entry.item)}
                    aria-current={isCurrent ? 'true' : undefined}
                    data-testid="agent-workspace-row"
                    className={linkClass}
                  >
                    <span className="flex items-center gap-1.5 text-xs">
                      <span aria-hidden className={`h-2 w-2 shrink-0 rounded-full ${AGENT_DOT[AGENT_BADGE_COLOR[badge]]}`} />
                      <span className="font-mono font-medium">{`${row.project_key}-${row.item_number}`}</span>
                      <span className={MUTED}>{t(`agent.status.${badge}`)}</span>
                    </span>
                    <span className="line-clamp-2 block break-words font-medium">{row.item_title}</span>
                    {row.wait_reason && <span className={`line-clamp-2 block break-words text-xs ${MUTED}`}>{row.wait_reason}</span>}
                    {labelled &&
                      (namespace ? (
                        <NamespaceBadge slug={namespace.slug} name={row.namespace_name} icon={namespace.icon} color={namespace.color} />
                      ) : (
                        <span className={`block truncate text-xs ${MUTED}`}>{row.namespace_name}</span>
                      ))}
                  </Link>
                </li>
              )
            })}
          </ul>
        </>
      )}
    </nav>
  )
}
