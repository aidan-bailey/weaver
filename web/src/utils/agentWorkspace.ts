import type { MyAgentSession } from '@/api/agentSessions'
import type { AssistantTab } from '@/api/assistantTypes'
import { agentChatStatus } from '@/utils/agentChats'
import { dockItemFromPath, dockItemOfRow, sameDockItem, type DockItem } from '@/utils/agentDock'
import { dockItemOf } from '@/utils/dock'
import { fromUrlSegment, toUrlSegment } from '@/utils/namespaceUrl'
import { isWaitingOnUser } from '@/utils/needsYou'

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

/** One row of the workspace rail: a loom session or an agent chat. */
export type RailEntry =
  | { kind: 'loom'; key: `loom:${string}`; item: DockItem; row: MyAgentSession }
  | { kind: 'chat'; key: `chat:${string}`; item: DockItem; tab: AssistantTab }

/** railEntries: waiting loom rows (isWaitingOnUser), then needs_you chats, then the other loom rows, then the other chats; each part keeps its input order (`chats` comes from agentChats, already sorted). */
export function railEntries(rows: MyAgentSession[], chats: AssistantTab[]): RailEntry[] {
  const loom = (row: MyAgentSession): RailEntry => ({ kind: 'loom', key: `loom:${row.id}`, item: dockItemOfRow(row), row })
  const chat = (tab: AssistantTab): RailEntry => ({ kind: 'chat', key: `chat:${tab.id}`, item: dockItemOf(tab.item!), tab })
  const waitingRows = rows.filter((r) => isWaitingOnUser(r))
  const otherRows = rows.filter((r) => !isWaitingOnUser(r))
  const waitingChats = chats.filter((c) => agentChatStatus(c) === 'needs_you')
  const otherChats = chats.filter((c) => agentChatStatus(c) !== 'needs_you')
  return [...waitingRows.map(loom), ...waitingChats.map(chat), ...otherRows.map(loom), ...otherChats.map(chat)]
}

/** currentEntryKey: the key of the row marked current: the current item's loom row, else its first chat row, else null. */
export function currentEntryKey(entries: RailEntry[], current: DockItem | null): string | null {
  const of = entries.filter((e) => sameDockItem(e.item, current))
  return (of.find((e) => e.kind === 'loom') ?? of[0])?.key ?? null
}

/**
 * workspaceMiddle: what the middle column shows: 'item' with loom off, or with loom on, the item's loom rows loaded,
 * none of them its, and an agent chat on it, or the chat list still loading (`chats` undefined: the item header
 * stands in, so a reload of a chat-only item never mounts the loom pane); else 'loom' (today's pane).
 */
export function workspaceMiddle(
  loom: boolean,
  shown: DockItem,
  rows: MyAgentSession[] | undefined,
  chats: AssistantTab[] | undefined,
): 'loom' | 'item' {
  if (!loom) return 'item'
  if (!rows || rows.some((r) => sameDockItem(dockItemOfRow(r), shown))) return 'loom'
  if (!chats) return 'item'
  return chats.some((c) => c.item && sameDockItem(dockItemOf(c.item), shown)) ? 'item' : 'loom'
}
