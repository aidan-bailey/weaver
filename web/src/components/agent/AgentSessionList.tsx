import { useId, type MouseEvent, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { MyAgentSession } from '@/api/agentSessions'
import { dockItemOfRow, sameDockItem, spansNamespaces, type DockItem } from '@/utils/agentDock'
import { AGENT_BADGE_COLOR, agentBadge } from '@/utils/agentSession'
import { itemPath } from '@/utils/globalView'

interface AgentSessionListProps {
  rows: MyAgentSession[]
  /** The item the dock shows; its chip is marked current. */
  current: DockItem | null
  onPick: (row: MyAgentSession) => void
}

/** A Badge colour (components/ui/Badge.tsx) to the dot's background. */
const DOT: Record<(typeof AGENT_BADGE_COLOR)[keyof typeof AGENT_BADGE_COLOR], string> = {
  gray: 'bg-gray-400',
  blue: 'bg-blue-500',
  green: 'bg-green-500',
  yellow: 'bg-yellow-500',
  red: 'bg-red-500',
  indigo: 'bg-indigo-500',
}

/** A click the browser should handle itself: another button, or a modifier (new tab, new window). */
function isModifiedClick(e: MouseEvent): boolean {
  return e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey
}

/** The user's agents as a strip of chips, one per item, in the order given. */
export function AgentSessionList({ rows, current, onPick }: AgentSessionListProps): ReactElement {
  const { t } = useTranslation()
  const idBase = useId()
  const labelled = spansNamespaces(rows)
  return (
    <nav aria-label={t('agentDock.yourAgents')} className="border-b border-gray-200 px-2 py-1 dark:border-gray-700">
      <ul className="flex gap-1 overflow-x-auto">
        {rows.map((row) => {
          const displayId = `${row.project_key}-${row.item_number}`
          const badge = agentBadge(row)
          const isCurrent = sameDockItem(dockItemOfRow(row), current)
          const tipId = `${idBase}-${row.id}`
          return (
            // The tooltip is fixed, not absolute: the strip scrolls, and a
            // scroll container would clip an absolutely positioned one. With
            // no top it keeps its static position, just below the strip (mt-8
            // pushes it under the chip). The dock sits at the window's right
            // edge, so right-2 pins it inside the window for every chip; a
            // left offset from the chip would run off the edge from the third
            // chip on.
            <li key={row.id} className="group/chip relative flex shrink-0">
              <a
                href={itemPath(row.namespace_slug, row.project_key, row.item_number)}
                onClick={(e) => {
                  if (isModifiedClick(e)) return
                  e.preventDefault()
                  onPick(row)
                }}
                aria-current={isCurrent ? 'true' : undefined}
                aria-describedby={tipId}
                data-testid="agent-dock-chip"
                className={`flex items-center gap-1.5 whitespace-nowrap rounded-md px-2 py-1 text-xs font-medium ${
                  isCurrent
                    ? 'bg-indigo-50 text-indigo-700 ring-1 ring-indigo-300 dark:bg-indigo-900/30 dark:text-indigo-300 dark:ring-indigo-700'
                    : 'text-gray-600 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800'
                }`}
              >
                <span aria-hidden className={`h-2 w-2 shrink-0 rounded-full ${DOT[AGENT_BADGE_COLOR[badge]]}`} />
                {displayId}
              </a>
              <span
                id={tipId}
                role="tooltip"
                className="pointer-events-none fixed right-2 z-50 mt-8 flex max-w-64 flex-col self-start rounded bg-gray-900 px-2 py-1 text-xs text-white opacity-0 transition-opacity group-focus-within/chip:opacity-100 group-hover/chip:opacity-100 dark:bg-gray-700"
              >
                <span className="truncate">{row.item_title}</span>
                <span className="truncate text-gray-300">{t(`agent.status.${badge}`)}</span>
                {labelled && <span className="truncate text-gray-300">{row.namespace_name}</span>}
              </span>
            </li>
          )
        })}
      </ul>
    </nav>
  )
}
