import type { AgentSessionView, MyAgentSession } from '@/api/agentSessions'
import { pageContextFromLocation } from '@/utils/assistantContext'
import { routeItem } from '@/utils/assistantTabs'
import { sessionMeaning } from '@/utils/agentStatus'
import { isWaitingOnUser } from '@/utils/needsYou'
import { isCustomerOnly, type NavUser } from '@/utils/sidebarNav'

// The agent view's decision rules (the one dock's other rules are in `dock.ts`), pure so Vitest can run them without a DOM. Keep this module free of
// `@/api/client` (type imports only from `@/api/*`): the client touches localStorage on import.

/** The work item the dock shows: the namespace is a slug (`default`), never the URL segment `d`. */
export interface DockItem {
  namespace: string
  projectKey: string
  itemNumber: number
}

/** dockAvailable: the dock exists only with loom enabled and for a signed-in user who is not customer-only ("The dock"). */
export function dockAvailable(loomEnabled: boolean, user: NavUser | null | undefined): boolean {
  return loomEnabled && !!user && !isCustomerOnly(user)
}

/** dockItemFromPath: the item an item-page path shows, null elsewhere ("Which item the dock is on"). */
export function dockItemFromPath(pathname: string): DockItem | null {
  const ref = routeItem(pageContextFromLocation(pathname, '', {}))
  return ref ? { namespace: ref.namespace, projectKey: ref.project_key, itemNumber: ref.number } : null
}

/** sameDockItem: both items exist and agree on namespace, project and number ("Which item the dock is on"). */
export function sameDockItem(a: DockItem | null | undefined, b: DockItem | null | undefined): boolean {
  return !!a && !!b && a.namespace === b.namespace && a.projectKey === b.projectKey && a.itemNumber === b.itemNumber
}

/** dockItemOfRow: the item an agents list row belongs to ("Which item the dock is on"). */
export function dockItemOfRow(row: Pick<MyAgentSession, 'namespace_slug' | 'project_key' | 'item_number'>): DockItem {
  return { namespace: row.namespace_slug, projectKey: row.project_key, itemNumber: row.item_number }
}

/** resolveDockItem: the route's item, else the last one shown, else the first row of the agents list (the Agents workspace). */
export function resolveDockItem(
  route: DockItem | null,
  last: DockItem | null,
  rows: MyAgentSession[] | undefined,
): DockItem | null {
  return route ?? last ?? (rows?.[0] ? dockItemOfRow(rows[0]) : null)
}

/** paneNamespace: the namespace a pane's requests pass, undefined for the active one to share the page's cache entries ("Which item the dock is on"). */
export function paneNamespace(itemNamespace: string, activeNamespace: string | undefined): string | undefined {
  return itemNamespace === activeNamespace ? undefined : itemNamespace
}

/** agentRoleCanManage: owners, admins, members and global admins may manage an agent ("The dock"). */
export function agentRoleCanManage(role: string | null | undefined, globalAdmin: boolean): boolean {
  return globalAdmin || role === 'owner' || role === 'admin' || role === 'member'
}

/**
 * rowOutOfDate: the live view disagrees with its row in the agents list, so the list is stale and refetches
 * ("Polling"). A view with no session (only a pending start) disagrees with any row. With loom read, the row and
 * the live view disagree when exactly one of them waits on the user (`isWaitingOnUser`, a close that waits on a
 * question included), when they mean different things (`sessionMeaning`: working, waiting on a job, idle, paused,
 * and so on, which the who line and the dock's dots print), or when their stored status labels differ.
 * The label is compared stored against stored (the row against the view's own session), since the API stores
 * what it read of loom on each view read, so one refetch makes the row equal the view's session.
 */
export function rowOutOfDate(row: MyAgentSession | undefined, view: AgentSessionView | null | undefined): boolean {
  if (!row || !view) return false
  if (!view.session || view.session.ended_at || view.session.id !== row.id) return true
  if (!view.loom) return false
  // Both sides are judged by the same facts: the view's own session (its close columns) with loom's live group,
  // verdict and status laid over it, so a close that waits on a question is seen on the live side too.
  const live = { ...view.session, session_group: view.loom.group, verdict: view.loom.verdict ?? null, status: view.loom.status }
  if (isWaitingOnUser(row) !== isWaitingOnUser(live)) return true
  if (sessionMeaning(row) !== sessionMeaning(live)) return true
  return (row.status_label ?? null) !== (view.session.status_label ?? null)
}

/** The parts of a mouse event `isPlainClick` reads. */
export interface ClickLike {
  button: number
  metaKey: boolean
  ctrlKey: boolean
  shiftKey: boolean
  altKey: boolean
}

/** isPlainClick: a primary-button click with no modifier, the one a link handles in this tab (a modified one opens a new tab or window). */
export function isPlainClick(e: ClickLike): boolean {
  return e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey
}

/** spansNamespaces: the agent rows come from more than one namespace, so it labels them ("The dock"). */
export function spansNamespaces(rows: Pick<MyAgentSession, 'namespace_slug'>[]): boolean {
  return new Set(rows.map((r) => r.namespace_slug)).size > 1
}
