import type { MyAgentSession } from '@/api/agentSessions'
import { dockItemFromPath, dockItemOfRow, type DockItem } from '@/utils/agentDock'
import { fromUrlSegment, toUrlSegment } from '@/utils/namespaceUrl'

// The Agents workspace's URL and the agent it shows, pure so Vitest can run them without a DOM. Keep this module
// free of `@/api/client` (type imports only from `@/api/*`): the client touches localStorage on import.
// `agentDock.ts` must never import this module, so the dependency runs one way and there is no cycle.

/** The workspace page's path, with or without a selected item after it. */
export const AGENT_WORKSPACE_PATH = '/user/agents'

// `/user/agents/:namespace/:itemRef`, where the item ref is the display ID. Project keys are `^[A-Z][A-Z0-9]{1,4}$`
// (api/internal/service/project.go), so the hyphen splits the key from the number unambiguously.
const SELECTION_PATTERN = /^\/user\/agents\/([^/]+)\/([A-Za-z][A-Za-z0-9]{1,4})-(\d+)\/?$/

/** workspacePath: the URL that selects the item, or the bare page for none. The default namespace writes as `d`. */
export function workspacePath(item: DockItem | null): string {
  if (!item) return AGENT_WORKSPACE_PATH
  return `${AGENT_WORKSPACE_PATH}/${toUrlSegment(item.namespace)}/${item.projectKey}-${item.itemNumber}`
}

/** workspaceItemFromPath: the item a workspace selection URL names, null for the bare page and for a partial or malformed selection. */
export function workspaceItemFromPath(pathname: string): DockItem | null {
  const match = pathname.match(SELECTION_PATTERN)
  if (!match) return null
  const itemNumber = Number(match[3])
  if (!Number.isSafeInteger(itemNumber) || itemNumber <= 0) return null
  return { namespace: fromUrlSegment(match[1]), projectKey: match[2].toUpperCase(), itemNumber }
}

/** isWorkspacePath: the path is the workspace page, with or without a selection after it. */
export function isWorkspacePath(pathname: string): boolean {
  return pathname === AGENT_WORKSPACE_PATH || pathname.startsWith(`${AGENT_WORKSPACE_PATH}/`)
}

/** dockRouteItem: the item an item page shows, else the item a workspace selection names, else null. */
export function dockRouteItem(pathname: string): DockItem | null {
  return dockItemFromPath(pathname) ?? workspaceItemFromPath(pathname)
}

/**
 * keptWorkspaceItem: the agent the workspace keeps showing when the URL selects none. It is the kept agent if there
 * is one, else the first row's, taken once the list has rows. While the URL selects an agent, nothing new is kept.
 */
export function keptWorkspaceItem(
  selection: DockItem | null,
  kept: DockItem | null,
  rows: MyAgentSession[] | undefined,
): DockItem | null {
  if (kept) return kept
  if (selection) return null
  return rows?.[0] ? dockItemOfRow(rows[0]) : null
}
