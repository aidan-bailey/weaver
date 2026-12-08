import type { AgentSessionView, MyAgentSession } from '@/api/agentSessions'
import { pageContextFromLocation } from '@/utils/assistantContext'
import { routeItem } from '@/utils/assistantTabs'
import { isWaitingOnUser } from '@/utils/needsYou'
import { isCustomerOnly, type NavUser } from '@/utils/sidebarNav'

// The Agents dock's decision rules, pure so Vitest can run them without a DOM. Keep this module free of
// `@/api/client` (type imports only from `@/api/*`): the client touches localStorage on import.

/** The work item the dock shows: the namespace is a slug (`default`), never the URL segment `d`. */
export interface DockItem {
  namespace: string
  projectKey: string
  itemNumber: number
}

/** Which of the two right-hand docks is open. */
export type DockOpen = { agents: boolean; assistant: boolean }

/** The preference key holding whether the Agents dock is open ("The dock"). */
export const AGENT_DOCK_OPEN_PREF = 'agent_dock_open'
/** The preference key holding the Agents dock's width ("The dock"). */
export const AGENT_DOCK_WIDTH_PREF = 'agent_dock_width'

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

/** dockItemOfRow: the item a strip row belongs to ("Which item the dock is on"). */
export function dockItemOfRow(row: Pick<MyAgentSession, 'namespace_slug' | 'project_key' | 'item_number'>): DockItem {
  return { namespace: row.namespace_slug, projectKey: row.project_key, itemNumber: row.item_number }
}

/** resolveDockItem: the route's item, else the last one shown, else the first row of the strip ("Which item the dock is on"). */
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

/** resolveDocks: which dock to close when both end up open, the one that was already open staying ("The dock"). */
export function resolveDocks(prev: DockOpen | null, next: DockOpen): 'agents' | 'assistant' | null {
  if (!next.agents || !next.assistant) return null
  if (prev?.agents && !prev.assistant) return 'agents'
  return 'assistant'
}

/** agentRoleCanManage: owners, admins, members and global admins may manage an agent ("The dock"). */
export function agentRoleCanManage(role: string | null | undefined, globalAdmin: boolean): boolean {
  return globalAdmin || role === 'owner' || role === 'admin' || role === 'member'
}

/** rowOutOfDate: the live view disagrees with the strip's row, so the list is stale and refetches ("Polling"). */
export function rowOutOfDate(row: MyAgentSession | undefined, view: AgentSessionView | null | undefined): boolean {
  if (!row || !view) return false
  if (view.session.ended_at || view.session.id !== row.id) return true
  if (!view.loom) return false
  return isWaitingOnUser(row) !== isWaitingOnUser({ session_group: view.loom.group, verdict: view.loom.verdict ?? null })
}

/** spansNamespaces: the strip's rows come from more than one namespace, so it labels them ("The dock"). */
export function spansNamespaces(rows: Pick<MyAgentSession, 'namespace_slug'>[]): boolean {
  return new Set(rows.map((r) => r.namespace_slug)).size > 1
}
