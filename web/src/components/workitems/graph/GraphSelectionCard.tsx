import { useEffect, useId, useRef, useState, type HTMLAttributes, type KeyboardEvent, type ReactNode, type Ref } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Ban, Bot, Check, ChevronDown, Pin, X } from 'lucide-react'
import { AgentButton } from '@/components/agent/AgentButton'
import { PriorityBadge } from '@/components/workitems/PriorityBadge'
import { ComplexityBadge } from '@/components/workitems/ComplexityBadge'
import { StatusBadge } from '@/components/workitems/StatusBadge'
import { TypeBadge } from '@/components/workitems/TypeBadge'
import { Button, buttonClass } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { Tooltip } from '@/components/ui/Tooltip'
import { useAuth } from '@/contexts/AuthContext'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useDockActions } from '@/hooks/useDock'
import type { GraphItemAssign } from '@/hooks/useGraphItemAssign'
import type { GraphItemMove } from '@/hooks/useGraphItemMove'
import type { WorkflowStatus } from '@/api/workflows'
import { useMembers } from '@/hooks/useProjects'
import { useProjectWorkflow } from '@/hooks/useWorkflows'
import { agentRoleCanManage, paneNamespace } from '@/utils/agentDock'
import { agentStateLines } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import { useLocalDateFormatter } from '@/hooks/useLocalDateFormatter'
import type { GraphNode, WorkItemGraph } from '@/utils/workItemGraph'
import { assignToMeAction, cardMoves, markDoneMove, type AssignToMe, type CardMove } from '@/utils/workItemGraphActions'
import { branchLine, readyLine, readyRule, type NodeAgent } from '@/utils/workItemGraphAgents'
import { GraphCardDetails } from './GraphCardDetails'
import { statusLabel as workflowStatusLabel } from '@/utils/workflowStatus'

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
  /** The view's Assign to me saves, which outlive the card. */
  assign: GraphItemAssign
  /** The node's agent session, its badge and mark; none for an item without a session, or with loom off. */
  agent?: NodeAgent
  /** Open item's plain click: the view's way to open the item (a double-click on the node takes it too). */
  onOpen: () => void
  /** Start agent's click: the view owns the dialog, so it outlives this card. */
  onStartAgent: () => void
  onClose: () => void
  /** The card floats where it was put instead of hanging beside its dot. */
  pinned: boolean
  /** The card's item is the current one: it has the ring, and the dock shows it. */
  current: boolean
  /** Pin's click: pins the card, or unpins a pinned one. */
  onPinToggle: () => void
  /** The card's Details part is open. A stand-in has none. */
  details: boolean
  /** Details' click: opens or closes the part. */
  onDetailsToggle: () => void
  /** The drag handle's listeners, spread on the header; given only to a pinned card. */
  headerProps?: HTMLAttributes<HTMLDivElement>
  /** The card's root, which the layer moves. */
  ref?: Ref<HTMLDivElement>
}

/**
 * A card for one item: a header with its identity, type, status and priority, Pin and Close, its
 * title, its state and agent, an actions row (Mark done, a Move to menu, Assign to me, the agent's
 * control, Open item and the Details toggle), and Details below it while open (`GraphCardDetails`). A stand-in
 * shows its identity and Open item only, has no Details, and makes no request.
 * `GraphCardLayer` positions it with a `transform` (beside its dot, or where it was pinned), and caps
 * its height at the canvas's (`--card-max-h`): past that it scrolls. Pin and Close carry
 * `data-card-control`, which tells the layer a click on them is not a click on the card.
 * It sits beside the canvas's container, not in it, so Sigma (which listens on that container) never
 * sees a press, a wheel turn or a double-click on the card, and needs no event stopped for it.
 */
export function GraphSelectionCard({
  node,
  graph,
  href,
  move,
  assign,
  agent,
  onOpen,
  onStartAgent,
  onClose,
  pinned,
  current: isCurrent,
  onPinToggle,
  details,
  onDetailsToggle,
  headerProps,
  ref,
}: GraphSelectionCardProps) {
  // The node as the graph holds it now: a settled move's refetch gives it its new status.
  const current = graph.nodes.get(node.id) ?? node
  // Named by its ID and title, so several open cards read apart.
  const nameId = useId()
  const idId = `${nameId}-id`
  const titleId = `${nameId}-title`
  const controls = { pinned, onPinToggle, onClose, headerProps, idId }
  return (
    <div
      ref={ref}
      role="group"
      aria-labelledby={`${idId} ${titleId}`}
      data-testid="work-item-graph-card"
      data-item={current.displayId}
      data-pinned={pinned}
      data-current={isCurrent}
      className="pointer-events-auto absolute left-0 top-0 w-80 space-y-2 rounded-lg border border-gray-200 bg-white p-3 text-sm shadow-lg dark:border-gray-700 dark:bg-gray-800 max-h-(--card-max-h) overflow-y-auto overscroll-contain"
    >
      {current.standIn ? (
        <>
          <CardHeader node={current} {...controls} />
          <CardTitle node={current} id={titleId} />
          <CardState node={current} />
          <div className="flex flex-wrap items-start gap-2">
            <OpenItem href={href} onOpen={onOpen} />
          </div>
        </>
      ) : (
        <LoadedCard
          node={current}
          href={href}
          move={move}
          assign={assign}
          agent={agent}
          onOpen={onOpen}
          onStartAgent={onStartAgent}
          controls={controls}
          titleId={titleId}
          details={details}
          onDetailsToggle={onDetailsToggle}
        />
      )}
    </div>
  )
}

/** The header's own controls, the drag handle's listeners and the ID span's id, which the card passes through. */
interface HeaderControls {
  pinned: boolean
  /** The display ID span's id: half the card's name. */
  idId: string
  onPinToggle: () => void
  onClose: () => void
  headerProps?: HTMLAttributes<HTMLDivElement>
}

function CardTitle({ node, id }: { node: GraphNode; id: string }) {
  return (
    <h2 id={id} className="line-clamp-3 break-words font-medium text-gray-900 dark:text-gray-100">
      {node.title}
    </h2>
  )
}

/**
 * The display ID, the type (a stand-in has none), the status, the priority, Pin and Close. While a
 * move is pending the status badge's place reads "Moving to …". A stand-in's badge colours by its
 * category alone. A pinned card is dragged by its header (`headerProps`).
 */
function CardHeader({
  node,
  statuses,
  pendingTo,
  pinned,
  onPinToggle,
  onClose,
  headerProps,
  idId,
}: {
  node: GraphNode
  statuses?: WorkflowStatus[]
  /** The label of the status a move in flight is going to. */
  pendingTo?: string
} & HeaderControls) {
  const { t } = useTranslation()
  const control = 'shrink-0 rounded text-gray-400 hover:text-gray-600 dark:text-gray-500 dark:hover:text-gray-300'
  return (
    <div {...headerProps} className={`flex items-start gap-1.5 ${headerProps ? 'cursor-move touch-none select-none' : ''}`}>
      <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-1.5 gap-y-1">
        <span id={idId} className="font-mono text-xs font-semibold text-gray-600 dark:text-gray-300">
          {node.displayId}
        </span>
        {node.type && <TypeBadge type={node.type} />}
        {pendingTo !== undefined ? (
          <span role="status" className={`inline-flex items-center gap-1.5 text-xs ${MUTED}`}>
            <Spinner size="sm" />
            {t('workitems.graph.card.moving', { status: pendingTo })}
          </span>
        ) : (
          <span data-testid="work-item-graph-card-status" className="inline-flex">
            <StatusBadge status={node.status} statuses={statuses} category={node.category} />
          </span>
        )}
        {node.priority && <PriorityBadge priority={node.priority} />}
        <ComplexityBadge complexity={node.complexity} />
      </div>
      <button
        type="button"
        data-card-control
        onClick={onPinToggle}
        aria-label={t(pinned ? 'workitems.graph.card.unpin' : 'workitems.graph.card.pin')}
        className={pinned ? 'shrink-0 rounded text-indigo-600 hover:text-indigo-800 dark:text-indigo-400 dark:hover:text-indigo-300' : control}
      >
        <Pin className={`h-4 w-4 ${pinned ? 'fill-current' : ''}`} aria-hidden="true" />
      </button>
      <button type="button" data-card-control onClick={onClose} aria-label={t('common.close')} className={control}>
        <X className="h-4 w-4" />
      </button>
    </div>
  )
}

/** Open item: a link to the item page that goes through the view's `onOpen` on a plain click, and is the browser's otherwise. */
function OpenItem({ href, onOpen }: { href: string; onOpen: () => void }) {
  const { t } = useTranslation()
  return (
    <Link
      to={href}
      className={buttonClass('secondary', 'sm')}
      onClick={(e) => {
        // A modifier key or a non-primary button is the browser's: a new tab or window.
        if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
        e.preventDefault()
        onOpen()
      }}
    >
      {t('workitems.graph.card.open')}
    </Link>
  )
}

/** The Blocked chip, the sub-item rollup and the agent's state; nothing when there is none of them. */
function CardState({ node, agent }: { node: GraphNode; agent?: NodeAgent }) {
  const { t } = useTranslation()
  const formatDate = useLocalDateFormatter()
  const rollup = node.subItems
  const hasRollup = rollup !== null && rollup.total > 0
  const rule = readyRule(node, agent)
  // No test of `rule` here: the sub-items rule needs a rollup and the merged rule an agent.
  if (!node.blocked && !hasRollup && !agent) return null
  const branch = agent ? branchLine(agent.session, t, formatDate) : null
  return (
    <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
      {node.blocked && <BlockedChip />}
      {rule && (
        <span data-testid="work-item-graph-card-ready" className="basis-full text-xs text-amber-700 dark:text-amber-300">
          {readyLine(rule, t)}
        </span>
      )}
      {hasRollup && (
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
            {branch && (
              <div data-testid="work-item-graph-card-branch" className={`break-all ${MUTED}`}>
                {branch}
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  )
}

/**
 * A loaded item's card. Its requests carry the item's namespace (the All-namespaces level shows
 * items of other namespaces), Details' included, and its moves come from the item type's workflow.
 * The header's status badge and the moves share one workflow read, so a viewer's badge is coloured
 * by the workflow too.
 * It stays mounted while that read is in error, and says so in place of the moves.
 */
function LoadedCard({
  node,
  href,
  move,
  assign,
  agent,
  onOpen,
  onStartAgent,
  controls,
  titleId,
  details,
  onDetailsToggle,
}: {
  node: GraphNode
  href: string
  move: GraphItemMove
  assign: GraphItemAssign
  agent?: NodeAgent
  onOpen: () => void
  onStartAgent: () => void
  controls: HeaderControls
  /** The title's id: half the card's name. */
  titleId: string
  details: boolean
  onDetailsToggle: () => void
}) {
  const { t } = useTranslation()
  const { user } = useAuth()
  const { activeNamespace } = useNamespaceContext()
  const { showAgent } = useDockActions()
  const ns = paneNamespace(node.namespaceSlug, activeNamespace?.slug)
  const { data: members } = useMembers(node.projectKey, ns)
  const { statuses, transitionsMap, ready, error, retry } = useProjectWorkflow(node.projectKey, node.type ?? undefined, ns)

  // As the agent pane computes it: until the members load, only a global admin may act.
  const globalAdmin = user?.global_role === 'admin'
  const memberRole = members?.find((m) => m.user_id === user?.id)?.role
  const myRole = memberRole ?? (globalAdmin ? 'owner' : null)
  const canEdit = agentRoleCanManage(myRole, globalAdmin)
  // From the real membership alone: the API refuses a global admin who isn't a member as an assignee.
  const offer = assignToMeAction(node.assigneeId, user?.id, memberRole)
  // Names the item's holder in a take-over's question.
  const nameOf = (id: string) => members?.find((m) => m.user_id === id)?.display_name ?? t('common.unknown')

  const statusLabel = (name: string) => workflowStatusLabel(t, name, statuses)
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
      <CardHeader node={node} statuses={statuses} pendingTo={pending ? statusLabel(pendingTo) : undefined} {...controls} />
      <CardTitle node={node} id={titleId} />
      <CardState node={node} agent={agent} />
      <div className="flex flex-wrap items-start gap-2">
        {canEdit && (
          <>
            {!ready && error ? (
              <div className="flex basis-full items-center justify-between gap-2">
                <span role="alert" className="text-xs text-red-700 dark:text-red-400">
                  {getLocalizedError(error, t, 'workitems.graph.card.workflowError')}
                </span>
                <Button size="sm" variant="secondary" onClick={retry}>
                  {t('workitems.graph.retry')}
                </Button>
              </div>
            ) : (
              <>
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
              </>
            )}
            <AssignToMeControl node={node} offer={offer} assign={assign} userId={user?.id} nameOf={nameOf} />
            <AgentButton
              projectKey={node.projectKey}
              itemNumber={node.itemNumber}
              displayId={node.displayId}
              namespace={ns}
              canStart={canEdit}
              isAssignee={node.assigneeId !== null && node.assigneeId === user?.id}
              assignHint={offer === 'none'}
              onOpen={() => showAgent({ namespace: node.namespaceSlug, projectKey: node.projectKey, itemNumber: node.itemNumber })}
              onStart={onStartAgent}
            />
          </>
        )}
        <OpenItem href={href} onOpen={onOpen} />
        {/* A click on it is a click on the card (no data-card-control): it makes a pinned card current. */}
        <Button size="sm" variant="ghost" aria-expanded={details} onClick={onDetailsToggle} className="ml-auto">
          {t('workitems.graph.card.details')}
          <ChevronDown className={`ml-1 h-3.5 w-3.5 transition-transform ${details ? 'rotate-180' : ''}`} aria-hidden="true" />
        </Button>
      </div>
      {details && <GraphCardDetails node={node} agent={agent} ns={ns} />}
    </>
  )
}

/**
 * Assign to me, or for a moment after it saved, "Assigned to you" in its place. On an item someone
 * else holds now (the hook reads it afresh) it asks first, in the view's dialog. The button stays
 * disabled while its save is pending, which lasts until the graph has the new assignee.
 */
function AssignToMeControl({
  node,
  offer,
  assign,
  userId,
  nameOf,
}: {
  node: GraphNode
  offer: AssignToMe
  assign: GraphItemAssign
  userId: string | undefined
  /** Names the item's holder in a take-over's question. */
  nameOf: (assigneeId: string) => string
}) {
  const { t } = useTranslation()
  if (assign.assigned.has(node.id)) {
    return (
      <span
        role="status"
        data-testid="work-item-graph-card-assigned"
        className="inline-flex items-center gap-1 self-center text-xs text-green-700 dark:text-green-400"
      >
        <Check className="h-3.5 w-3.5" aria-hidden="true" />
        {t('workitems.graph.card.assigned')}
      </span>
    )
  }
  if (offer === 'none' || !userId) return null
  const pending = assign.pending.has(node.id)
  return (
    <Button size="sm" variant="secondary" disabled={pending} onClick={() => void assign.assign(node, userId, nameOf)}>
      {pending && <Spinner size="sm" className="mr-1" />}
      {t('workitems.graph.card.assignToMe')}
    </Button>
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
 * the canvas, holds it). Arrow keys move between the enabled entries, Home and End go to the first
 * and last, Tab closes the menu and lets the focus move on, Escape (on an entry or the toggle) closes
 * the menu and goes no further, and a press outside it closes it.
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
  const menuId = useId()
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

  // The keys of an open menu, from its entries and from its toggle (the focus starts on the first entry).
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (!shown) return
    if (e.key === 'Escape') {
      // Handled here: the view's Escape would otherwise clear the selection.
      e.preventDefault()
      e.stopPropagation()
      setOpen(false)
      rootRef.current?.querySelector<HTMLButtonElement>('[aria-haspopup="menu"]')?.focus()
      return
    }
    if (e.key === 'Tab') {
      // The key is the browser's: the focus moves on from where it is, and the menu closes behind it.
      setOpen(false)
      return
    }
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp' && e.key !== 'Home' && e.key !== 'End') return
    e.preventDefault()
    const list = enabledItems(menuRef.current)
    if (list.length === 0) return
    if (e.key === 'Home') return list[0].focus()
    if (e.key === 'End') return list[list.length - 1].focus()
    const at = list.indexOf(document.activeElement as HTMLButtonElement)
    const next = e.key === 'ArrowDown' ? (at + 1) % list.length : (at <= 0 ? list.length : at) - 1
    list[next].focus()
  }

  return (
    <div ref={rootRef} onKeyDown={onKeyDown} className="contents">
      <Button
        size="sm"
        variant="secondary"
        aria-haspopup="menu"
        aria-expanded={shown}
        aria-controls={shown ? menuId : undefined}
        disabled={disabled}
        onClick={() => setOpen((v) => !v)}
      >
        {t('workitems.graph.card.moveTo')}
        <ChevronDown className="ml-1 h-3.5 w-3.5" aria-hidden="true" />
      </Button>
      {shown && (
        <div
          ref={menuRef}
          id={menuId}
          role="menu"
          aria-label={t('workitems.graph.card.moveTo')}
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
                className={`block w-full px-3 py-1.5 text-start text-sm focus:outline-none ${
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
