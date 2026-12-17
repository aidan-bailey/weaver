import type { MyAgentSession } from '@/api/agentSessions'
import type { AssistantTab } from '@/api/assistantTypes'
import { dockItemFromPath, dockItemOfRow, sameDockItem, type DockItem } from '@/utils/agentDock'
import { dockItemOf } from '@/utils/dock'
import { fromUrlSegment, toUrlSegment } from '@/utils/namespaceUrl'
import { chatWaitKind, waitKind } from '@/utils/needsYou'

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

/** The rail's groups, in the order they show: what needs an answer, what finished and awaits review, then the rest. */
export type RailGroup = 'answer' | 'review' | 'other'

const RAIL_GROUPS: RailGroup[] = ['answer', 'review', 'other']

/** One row of the workspace rail: a loom session or an agent chat, with the group it shows in. */
export type RailEntry =
  | { kind: 'loom'; key: `loom:${string}`; group: RailGroup; item: DockItem; row: MyAgentSession }
  | { kind: 'chat'; key: `chat:${string}`; group: RailGroup; item: DockItem; tab: AssistantTab }

/**
 * railEntries: the answer group's loom rows then chats, the review group's, then the other group's; each part
 * keeps its input order (`chats` comes from agentChats, already sorted). A loom row's group is its waitKind, a
 * chat's its chatWaitKind; none is 'other'.
 */
export function railEntries(rows: MyAgentSession[], chats: AssistantTab[]): RailEntry[] {
  const loom = (row: MyAgentSession): RailEntry => ({
    kind: 'loom', key: `loom:${row.id}`, group: waitKind(row) ?? 'other', item: dockItemOfRow(row), row,
  })
  const chat = (tab: AssistantTab): RailEntry => ({
    kind: 'chat', key: `chat:${tab.id}`, group: chatWaitKind(tab) ?? 'other', item: dockItemOf(tab.item!), tab,
  })
  const entries = [...rows.map(loom), ...chats.map(chat)]
  return RAIL_GROUPS.flatMap((group) => entries.filter((e) => e.group === group))
}

/** railGroups: the entries (as railEntries orders them) split into their groups, only the groups that have entries, in the rail's order. */
export function railGroups(entries: RailEntry[]): { group: RailGroup; entries: RailEntry[] }[] {
  return RAIL_GROUPS.map((group) => ({ group, entries: entries.filter((e) => e.group === group) })).filter((g) => g.entries.length > 0)
}

/** currentEntryKey: the key of the row marked current: the current item's loom row, else its first chat row, else null. */
export function currentEntryKey(entries: RailEntry[], current: DockItem | null): string | null {
  const of = entries.filter((e) => sameDockItem(e.item, current))
  return (of.find((e) => e.kind === 'loom') ?? of[0])?.key ?? null
}

/** What the workspace knows of the shown item's own session when it is not among the user's rows. */
export type SelectedSession = 'live' | 'none' | 'unknown'

/**
 * workspaceMiddle: what the middle column shows: 'item' with loom off, or with loom on, none of the item's loom rows
 * the user's own and an agent chat on it (the item's header stands in), or the chat list still loading (`chats`
 * undefined: so a reload of a chat-only item never mounts the loom pane); else 'loom' (today's pane). A chat-only
 * item whose own session is live (`session`: another user's agent, which the rows never list) shows the loom pane.
 */
export function workspaceMiddle(
  loom: boolean,
  shown: DockItem,
  rows: MyAgentSession[] | undefined,
  chats: AssistantTab[] | undefined,
  session: SelectedSession,
): 'loom' | 'item' {
  if (!loom) return 'item'
  if (!rows || rows.some((r) => sameDockItem(dockItemOfRow(r), shown))) return 'loom'
  if (!chats) return 'item'
  if (!chats.some((c) => c.item && sameDockItem(dockItemOf(c.item), shown))) return 'loom'
  return session === 'live' ? 'loom' : 'item'
}
