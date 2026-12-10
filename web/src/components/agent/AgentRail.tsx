import type { ReactElement } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import type { MyAgentSession } from '@/api/agentSessions'
import { NamespaceBadge } from '@/components/NamespaceBadge'
import { Spinner } from '@/components/ui/Spinner'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { dockItemOfRow, sameDockItem, spansNamespaces, type DockItem } from '@/utils/agentDock'
import { AGENT_BADGE_COLOR, agentBadge } from '@/utils/agentSession'
import { workspacePath } from '@/utils/agentWorkspace'
import { getLocalizedError } from '@/utils/apiError'
import { AGENT_DOT, BORDER, ERROR_TEXT, MUTED } from './styles'

interface AgentRailProps {
  /** The user's agents in the order to list them; undefined while they load. */
  rows: MyAgentSession[] | undefined
  /** The list's load error, shown while there are no rows. */
  error: unknown
  /** The item the workspace shows; its row is marked current. */
  current: DockItem | null
  /** The page sets the rail's width and its visibility on a narrow screen. */
  className?: string
}

/** The user's agents as a column of rows, each linking to the workspace with that agent selected. */
export function AgentRail({ rows, error, current, className = '' }: AgentRailProps): ReactElement {
  const { t } = useTranslation()
  const { namespaces } = useNamespaceContext()
  const labelled = rows ? spansNamespaces(rows) : false
  const yourAgents = t('agentDock.yourAgents')

  return (
    <nav aria-label={yourAgents} className={`min-h-0 flex-col ${BORDER} ${className}`}>
      <h2 className="px-3 pb-2 text-sm font-semibold text-gray-900 dark:text-gray-100">{yourAgents}</h2>
      {!rows ? (
        error ? (
          <p className={`px-3 py-2 text-sm ${ERROR_TEXT}`} role="alert">
            {getLocalizedError(error, t, 'agentDock.loadFailed')}
          </p>
        ) : (
          <div className="flex justify-center py-4">
            <Spinner />
          </div>
        )
      ) : rows.length === 0 ? (
        <p className={`px-3 py-2 text-sm ${MUTED}`}>{t('agentDock.empty')}</p>
      ) : (
        <ul className="min-h-0 flex-1 space-y-1 overflow-y-auto overscroll-contain">
          {rows.map((row) => {
            const badge = agentBadge(row)
            const isCurrent = sameDockItem(dockItemOfRow(row), current)
            const namespace = namespaces.find((ns) => ns.slug === row.namespace_slug)
            return (
              <li key={row.id}>
                <Link
                  to={workspacePath(dockItemOfRow(row))}
                  aria-current={isCurrent ? 'true' : undefined}
                  data-testid="agent-workspace-row"
                  className={`block space-y-0.5 rounded-md px-3 py-2 text-sm ${
                    isCurrent
                      ? 'bg-indigo-50 text-indigo-700 ring-1 ring-indigo-300 dark:bg-indigo-900/30 dark:text-indigo-300 dark:ring-indigo-700'
                      : 'text-gray-700 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800'
                  }`}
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
      )}
    </nav>
  )
}
