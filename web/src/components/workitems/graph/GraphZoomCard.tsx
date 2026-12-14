import { useMemo, type MouseEvent, type PointerEvent, type Ref } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import type { WorkflowStatus } from '@/api/workflows'
import { StatusBadge } from '@/components/workitems/StatusBadge'
import { TypeBadge } from '@/components/workitems/TypeBadge'
import { agentStateLines } from '@/utils/agentSession'
import { localDateFormatter } from '@/utils/localTime'
import type { GraphNode } from '@/utils/workItemGraph'
import { agentMarkImage, mergeState, readyLine, readyRule, type NodeAgent } from '@/utils/workItemGraphAgents'
import { nodeFaded, priorityMark } from '@/utils/workItemGraphPaint'
import { BlockedChip } from './GraphSelectionCard'

export interface GraphZoomCardProps {
  node: GraphNode
  /** The node's agent session; no agent row without one. */
  agent?: NodeAgent
  /** The project's statuses, which name and colour the badge as the List does; without them, the node's name and category do. */
  statuses?: WorkflowStatus[]
  /** The item page's address: the card is a link to it, so the browser's own new-tab gestures work. */
  href: string
  /** The item is current while its full card is pinned elsewhere: the card has the ring's indigo border. */
  current: boolean
  /** The agent mark's colour (the canvas's label colour). */
  markInk: string
  /** The card's root, which the layer centres on its node. */
  ref?: Ref<HTMLAnchorElement>
  onClick: (e: MouseEvent<HTMLAnchorElement>) => void
  onPointerDown?: (e: PointerEvent<HTMLAnchorElement>) => void
}

/**
 * A node drawn as a card while the canvas is zoomed in: its priority mark, ID, status and Blocked or
 * Can start chip, its title on one line, and its agent's mark and state. It makes no request.
 * A done, cancelled or stand-in item's content fades while the background stays opaque, so the card
 * still hides what is behind it; a ready-to-close item (by either rule) has an amber outline, and its words are screen-reader text.
 * The agent row ends with the branch's merge state, inside the one truncating span so the agent state keeps priority, in the card's three lines. `GraphCardLayer` centres
 * it on its node with a `transform` and stacks it (`z-[1]`, raised on hover and focus).
 */
export function GraphZoomCard({ node, agent, statuses, href, current, markInk, ref, onClick, onPointerDown }: GraphZoomCardProps) {
  const { t, i18n } = useTranslation()
  const formatDate = useMemo(() => localDateFormatter(i18n.language), [i18n.language])
  const faded = nodeFaded(node)
  const mark = priorityMark(node.priority)
  const border = current ? 'border-2 border-indigo-500 px-[7px] py-[5px]' : 'border border-gray-200 px-2 py-1.5 dark:border-gray-700'
  // A ready card's amber outline stands in for the browser's focus outline; any other card hides it, so
  // the ring is its one focus mark.
  const rule = readyRule(node, agent)
  const merge = agent ? mergeState(agent.session, t, formatDate) : null
  const ready = rule !== null ? 'outline-2 outline-amber-500 dark:outline-amber-400' : 'focus-visible:outline-none'
  return (
    <Link
      ref={ref}
      to={href}
      draggable={false}
      data-testid="work-item-graph-zoom-card"
      data-item={node.displayId}
      data-current={String(current)}
      data-faded={String(faded)}
      data-ready={String(rule !== null)}
      data-ready-rule={rule ?? ''}
      onClick={onClick}
      onPointerDown={onPointerDown}
      className={`pointer-events-auto absolute left-0 top-0 w-56 touch-none select-none rounded-md bg-white text-xs shadow-md dark:bg-gray-800 focus-visible:ring-2 focus-visible:ring-indigo-500 ${border} ${ready} ${
        current ? 'z-[2]' : 'z-[1]'
      } hover:z-[3] focus-visible:z-[3]`}
    >
      <div className={`space-y-0.5 ${faded ? 'opacity-50' : ''}`}>
        <div className="flex min-w-0 items-center gap-1.5">
          {mark && <span className="shrink-0 font-bold text-gray-900 dark:text-gray-100">{mark}</span>}
          <span className="shrink-0 font-mono font-semibold text-gray-600 dark:text-gray-300">{node.displayId}</span>
          <span className="min-w-0 shrink overflow-hidden">
            <StatusBadge status={node.status} statuses={statuses} category={node.category} tooltip={false} />
          </span>
          <span className="ml-auto shrink-0">
            {node.blocked ? (
              <BlockedChip />
            ) : node.canStart ? (
              <span className="inline-flex items-center rounded-full bg-green-100 px-1.5 py-0.5 text-xs font-medium text-green-700 dark:bg-green-900/60 dark:text-green-300">
                {t('workitems.graph.legend.canStart')}
              </span>
            ) : null}
          </span>
        </div>
        {/* The card hides its dot's shape, so it names the type, on the title's line: the header has no room to spare. */}
        <div className="flex min-w-0 items-center gap-1.5">
          {node.type && <TypeBadge type={node.type} className="shrink-0" />}
          <p className="min-w-0 truncate text-sm font-medium text-gray-900 dark:text-gray-100">{node.title}</p>
        </div>
        {agent && (
          <div className="flex min-w-0 items-center gap-1.5 text-gray-700 dark:text-gray-300">
            {agent.mark && <img alt="" src={agentMarkImage(agent.mark, markInk)} className="h-3 w-3 shrink-0" />}
            <span className="min-w-0 truncate">
              {agentStateLines(agent.session, t)[0]}
              {merge && (
                <span data-testid="work-item-graph-zoom-card-branch">
                  {' · '}
                  {merge}
                </span>
              )}
            </span>
          </div>
        )}
      </div>
      {rule && (
        <span data-testid="work-item-graph-zoom-card-ready" className="sr-only">
          {readyLine(rule, t)}
        </span>
      )}
    </Link>
  )
}
