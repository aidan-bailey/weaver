import { useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Ban, Bot, ChevronDown, X } from 'lucide-react'
import { AgentButton } from '@/components/agent/AgentButton'
import { PriorityBadge } from '@/components/workitems/PriorityBadge'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { Tooltip } from '@/components/ui/Tooltip'
import { useAuth } from '@/contexts/AuthContext'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useDockActions } from '@/hooks/useDock'
import type { GraphItemMove } from '@/hooks/useGraphItemMove'
import { useMembers } from '@/hooks/useProjects'
import { useProjectWorkflow } from '@/hooks/useWorkflows'
import { agentRoleCanManage, paneNamespace } from '@/utils/agentDock'
import { agentStateLines } from '@/utils/agentSession'
import type { GraphNode, WorkItemGraph } from '@/utils/workItemGraph'
import { cardMoves, markDoneMove, type CardMove } from '@/utils/workItemGraphActions'
import type { NodeAgent } from '@/utils/workItemGraphAgents'

/** The red Blocked chip of a node's tooltip and its selection card. */
export function BlockedChip() {
  const { t } = useTranslation()
  return (
    <span className="inline-flex items-center gap-1 rounded-full bg-red-100 px-1.5 py-0.5 text-xs font-medium text-red-700 dark:bg-red-900/60 dark:text-red-300">
      <Ban className="h-3 w-3" aria-hidden="true" />
      {t('workitems.blocked.badge')}
    </span>
  )
}

const MUTED = 'text-gray-500 dark:text-gray-400'

export interface GraphSelectionCardProps {
  node: GraphNode
  graph: WorkItemGraph
  /** The item page's address. */
  href: string
  move: GraphItemMove
  /** The node's agent session, its badge and mark; none for an item without a session, or with loom off. */
  agent?: NodeAgent
  onClose: () => void
}

/**
 * The card beside the selected node: its identity, its status moves (Mark done and a Move to menu),
 * its agent's state and control, and a link to the item. A stand-in shows its identity and the link only, and
 * makes no request. The view places it; the card hangs toward the canvas's middle from the anchor
 * the view moves (`data-left` and `data-above` on the `group/sel` ancestor), shifted by `--sel-dx`
 * and `--sel-dy` to stay inside the canvas, and no taller than it (`--sel-max-h`): past that it scrolls.
 * It sits beside the canvas's container, not in it, so Sigma (which listens on that container) never
 * sees a press, a wheel turn or a double-click on the card, and needs no event stopped for it.
 */
export function GraphSelectionCard({ node, graph, href, move, agent, onClose }: GraphSelectionCardProps) {
  const { t } = useTranslation()
  // The node as the graph holds it now: a settled move's refetch gives it its new status.
  const current = graph.nodes.get(node.id) ?? node
  return (
    <div
      role="group"
      aria-label={t('workitems.graph.card.label')}
      data-testid="work-item-graph-card"
      className="absolute z-10 w-72 space-y-2 rounded-lg border border-gray-200 bg-white p-3 text-sm shadow-lg dark:border-gray-700 dark:bg-gray-800 left-(--sel-off) top-(--sel-off) group-data-[left=true]/sel:left-auto group-data-[left=true]/sel:right-(--sel-off) group-data-[above=true]/sel:top-auto group-data-[above=true]/sel:bottom-(--sel-off) translate-x-(--sel-dx) translate-y-(--sel-dy) max-h-(--sel-max-h) overflow-y-auto overscroll-contain"
    >
      <div className="flex items-start justify-between gap-2">
        <span className="font-mono text-xs font-semibold text-gray-600 dark:text-gray-300">{current.displayId}</span>
        <button
          type="button"
          onClick={onClose}
          aria-label={t('common.close')}
          className="shrink-0 rounded text-gray-400 hover:text-gray-600 dark:text-gray-500 dark:hover:text-gray-300"
        >
          <X className="h-4 w-4" />
        </button>
      </div>
      <p className="line-clamp-3 break-words font-medium text-gray-900 dark:text-gray-100">{current.title}</p>
      {current.standIn ? (
        <CardState node={current} status={t(`workitems.statuses.${current.status}`, { defaultValue: current.status })} />
      ) : (
        <CardActions node={current} move={move} agent={agent} />
      )}
      <div>
        <Link to={href} className="text-sm font-medium text-indigo-600 hover:text-indigo-800 dark:text-indigo-400 dark:hover:text-indigo-300">
          {t('workitems.graph.card.open')}
        </Link>
      </div>
    </div>
  )
}

/** The status line, the priority, the Blocked chip, the sub-item rollup and the agent's state. */
function CardState({ node, status, pendingTo, agent }: { node: GraphNode; status: string; pendingTo?: string; agent?: NodeAgent }) {
  const { t } = useTranslation()
  const rollup = node.subItems
  return (
    <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
      {pendingTo !== undefined ? (
        <span role="status" className={`inline-flex items-center gap-1.5 ${MUTED}`}>
          <Spinner size="sm" />
          {t('workitems.graph.card.moving', { status: pendingTo })}
        </span>
      ) : (
        <span data-testid="work-item-graph-card-status" className="text-gray-700 dark:text-gray-300">
          {status}
        </span>
      )}
      {node.priority && <PriorityBadge priority={node.priority} />}
      {node.blocked && <BlockedChip />}
      {rollup && rollup.total > 0 && (
        <span className={`basis-full text-xs ${MUTED}`}>
          {t('workitems.graph.progress', { completed: rollup.completed, total: rollup.total })}
        </span>
      )}
      {agent && (
        <div data-testid="work-item-graph-card-agent" className="flex basis-full items-start gap-1.5 text-xs">
          <Bot className={`mt-px h-3.5 w-3.5 shrink-0 ${MUTED}`} aria-hidden="true" />
          <div>
            {agentStateLines(agent.session, t).map((line, i) => (
              <div key={i} className={i > 0 ? MUTED : 'text-gray-700 dark:text-gray-300'}>
                {line}
              </div>
            ))}
          </div>
        </div>
      )}
    </div>
  )
}

/**
 * A loaded item's state and actions. Its requests carry the item's namespace (the All-namespaces
 * level shows items of other namespaces), and its moves come from the item type's workflow.
 */
function CardActions({ node, move, agent }: { node: GraphNode; move: GraphItemMove; agent?: NodeAgent }) {
  const { t } = useTranslation()
  const { user } = useAuth()
  const { activeNamespace } = useNamespaceContext()
  const { showAgent } = useDockActions()
  const ns = paneNamespace(node.namespaceSlug, activeNamespace?.slug)
  const { data: members } = useMembers(node.projectKey, ns)
  const { statuses, transitionsMap, ready } = useProjectWorkflow(node.projectKey, node.type ?? undefined, ns)

  // As the agent pane computes it: until the members load, only a global admin may act.
  const globalAdmin = user?.global_role === 'admin'
  const myRole = members?.find((m) => m.user_id === user?.id)?.role ?? (globalAdmin ? 'owner' : null)
  const canEdit = agentRoleCanManage(myRole, globalAdmin)

  const statusLabel = (name: string) =>
    t(`workitems.statuses.${name}`, { defaultValue: statuses.find((s) => s.name === name)?.display_name ?? name })
  // No moves until the item type's workflow is known: the default workflow's may be refused.
  const moves = ready ? cardMoves(node, statuses, transitionsMap) : []
  const done = markDoneMove(moves)
  const pendingTo = move.pending.get(node.id)
  const pending = pendingTo !== undefined
  const remaining = node.subItems ? node.subItems.total - node.subItems.completed : 0
  const hint = t('subItems.incompleteHint', { count: remaining })
  const onMove = (to: CardMove) => void move.move(node, to)

  return (
    <>
      <CardState node={node} status={statusLabel(node.status)} pendingTo={pending ? statusLabel(pendingTo) : undefined} agent={agent} />
      {canEdit && (
        <div className="flex flex-wrap items-start gap-2">
          {done && (
            <DisabledHint hint={done.blockedBySubItems ? hint : undefined}>
              <Button size="sm" disabled={pending || done.blockedBySubItems} onClick={() => onMove(done)}>
                {t('workitems.graph.card.markDone')}
              </Button>
            </DisabledHint>
          )}
          {moves.length > 0 && (
            <MoveMenu moves={moves} disabled={pending} statusLabel={statusLabel} hint={hint} onMove={onMove} />
          )}
          <AgentButton
            projectKey={node.projectKey}
            itemNumber={node.itemNumber}
            displayId={node.displayId}
            namespace={ns}
            canStart={canEdit}
            isAssignee={node.assigneeId !== null && node.assigneeId === user?.id}
            onOpen={() => showAgent({ namespace: node.namespaceSlug, projectKey: node.projectKey, itemNumber: node.itemNumber })}
          />
        </div>
      )}
    </>
  )
}

/** Wraps a control in the styled tooltip that says why it is disabled; no tooltip without a hint. */
function DisabledHint({ hint, block, children }: { hint: string | undefined; block?: boolean; children: ReactNode }) {
  if (!hint) return <>{children}</>
  return (
    <Tooltip content={hint} className={block ? 'relative block w-full' : undefined}>
      {children}
    </Tooltip>
  )
}

/** A menu's entries that take the focus, in order. */
function enabledItems(menu: HTMLElement | null): HTMLButtonElement[] {
  return Array.from(menu?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:not(:disabled)') ?? [])
}

/**
 * The Move to button and its menu, which opens in the card's flow (so the card, which stays inside
 * the canvas, holds it). Arrow keys move between the enabled entries, Escape closes the menu and
 * goes no further, and a press outside it closes it.
 */
function MoveMenu({
  moves,
  disabled,
  statusLabel,
  hint,
  onMove,
}: {
  moves: CardMove[]
  disabled: boolean
  statusLabel: (name: string) => string
  hint: string
  onMove: (to: CardMove) => void
}) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const rootRef = useRef<HTMLDivElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)
  const shown = open && !disabled

  useEffect(() => {
    if (!shown) return
    enabledItems(menuRef.current)[0]?.focus()
    // Capture: a press inside the card that something below stops from bubbling still closes the menu.
    const onMouseDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) setOpen(false)
    }
    document.addEventListener('mousedown', onMouseDown, true)
    return () => document.removeEventListener('mousedown', onMouseDown, true)
  }, [shown])

  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === 'Escape') {
      // Handled here: the view's Escape would otherwise clear the selection.
      e.preventDefault()
      e.stopPropagation()
      setOpen(false)
      rootRef.current?.querySelector<HTMLButtonElement>('[aria-haspopup="menu"]')?.focus()
      return
    }
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return
    e.preventDefault()
    const list = enabledItems(menuRef.current)
    if (list.length === 0) return
    const at = list.indexOf(document.activeElement as HTMLButtonElement)
    const next = e.key === 'ArrowDown' ? (at + 1) % list.length : (at <= 0 ? list.length : at) - 1
    list[next].focus()
  }

  return (
    <div ref={rootRef} className="contents">
      <Button
        size="sm"
        variant="secondary"
        aria-haspopup="menu"
        aria-expanded={shown}
        disabled={disabled}
        onClick={() => setOpen((v) => !v)}
      >
        {t('workitems.graph.card.moveTo')}
        <ChevronDown className="ml-1 h-3.5 w-3.5" aria-hidden="true" />
      </Button>
      {shown && (
        <div
          ref={menuRef}
          role="menu"
          aria-label={t('workitems.graph.card.moveTo')}
          onKeyDown={onKeyDown}
          className="basis-full rounded-md border border-gray-200 py-1 dark:border-gray-700"
        >
          {moves.map((m) => (
            <DisabledHint key={m.status} hint={m.blockedBySubItems ? hint : undefined} block>
              <button
                type="button"
                role="menuitem"
                disabled={m.blockedBySubItems}
                onClick={() => {
                  setOpen(false)
                  onMove(m)
                }}
                className={`block w-full px-3 py-1.5 text-left text-sm focus:outline-none ${
                  m.blockedBySubItems
                    ? 'cursor-not-allowed text-gray-400 dark:text-gray-500'
                    : 'text-gray-700 hover:bg-gray-50 focus:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-700 dark:focus:bg-gray-700'
                }`}
              >
                {statusLabel(m.status)}
              </button>
            </DisabledHint>
          ))}
        </div>
      )}
    </div>
  )
}
