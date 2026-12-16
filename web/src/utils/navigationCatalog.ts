/**
 * The command palette's navigation catalog.
 *
 * A flat, gated, already-translated list of everywhere the signed-in user can
 * go, derived from the shared sidebar definitions in `@/utils/sidebarNav` so a
 * page added to a sidebar shows up here without a second edit.
 *
 * `buildNavigationCatalog` is a pure function: every input is passed in
 * explicitly, so all the gating can be unit-tested without rendering React.
 * `useNavigationCatalog` (`@/hooks/useNavigationCatalog`) is the thin wrapper
 * that gathers those inputs from context.
 *
 * Gating is real, not cosmetic: the admin group only exists for system admins
 * and a namespace's Settings row only for a non-default namespace, so the
 * catalog can never contain a row that would 403 on click.
 *
 * This module must stay free of `@/api/client` — see `@/utils/sidebarNav`.
 */
import { Bot, Building2, FolderKanban, Settings } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import {
  isCustomerOnly,
  isSystemAdmin,
  preferencesNavItems,
  scopedNavItems,
  systemSettingsNavItems,
  userNavItems,
} from '@/utils/sidebarNav'
import type { NavUser, SidebarNavItem, Translate } from '@/utils/sidebarNav'
import type { Scope } from '@/utils/scope'
import { AGENT_WORKSPACE_PATH } from '@/utils/agentWorkspace'

/** Which section of the palette an entry belongs to. */
export type NavigationGroupId = 'scope' | 'user' | 'preferences' | 'admin' | 'namespace'

/**
 * What activating an entry does. `route` is an ordinary client-side navigation;
 * `namespace` must call `setActiveNamespace(slug)` instead — switching
 * namespaces is context state, not a URL.
 */
export type NavigationTarget =
  | { kind: 'route'; to: string }
  | { kind: 'namespace'; slug: string }

export interface NavigationEntry {
  /** Stable identity, unique across the catalog. Use as the React key. */
  id: string
  /** Translated, user-visible label — the only field the matcher looks at. */
  label: string
  /** Lucide icon mirroring the sidebar the entry came from. */
  icon: LucideIcon
  group: NavigationGroupId
  target: NavigationTarget
  /**
   * Present on namespace rows so the palette can render `<NamespaceIcon>` with
   * the namespace's own icon and colour instead of the generic `icon`.
   */
  namespace?: { slug: string; icon: string; color: string }
}

/** The subset of `Namespace` (`@/api/namespaces`) the catalog needs. */
export interface CatalogNamespace {
  slug: string
  display_name: string
  icon: string
  color: string
  is_default: boolean
}

export interface NavigationCatalogInput {
  t: Translate
  /** `p` from `useNamespacePath` — prefixes a path with the active namespace segment. */
  p: (path: string) => string
  /** Maps a namespace slug to its URL segment (`toUrlSegment`). */
  toSegment: (slug: string) => string
  user: NavUser | null | undefined
  /** The current scope; its pages are the `scope` group. */
  scope: Scope
  /** Namespaces the user has access to. */
  namespaces: readonly CatalogNamespace[]
  /** Whether the loom integration is on, which adds the Agents pages. */
  agentsEnabled?: boolean
  /** Whether the user has the assistant, which adds the Agents pages too. */
  assistant?: boolean
}

function fromSidebar(group: NavigationGroupId, items: SidebarNavItem[]): NavigationEntry[] {
  return items.map((item) => ({
    id: `${group}:${item.to}`,
    label: item.label,
    icon: item.icon,
    group,
    target: { kind: 'route', to: item.to },
  }))
}

/**
 * Build the full navigation catalog for a user. Order is stable: the scope's
 * pages, personal pages, preferences, system settings, namespaces.
 */
export function buildNavigationCatalog(input: NavigationCatalogInput): NavigationEntry[] {
  const { t, p, toSegment, user, scope, namespaces, agentsEnabled, assistant } = input
  const agentPages = !!agentsEnabled || !!assistant
  const entries: NavigationEntry[] = []

  // The scope's pages, the sidebar's list minus its greyed-out entries (a
  // palette row that can't be opened has no use). The builder applies both
  // customer gates: a customer in the scope's project gets Support and nothing
  // else, and a customer in every project gets nothing under All.
  entries.push(
    ...fromSidebar(
      'scope',
      scopedNavItems(t, scope, user, agentPages).filter((item) => !item.disabled),
    ),
  )

  // The project list. Deliberately first in the `user` group and outside the
  // `isCustomerOnly` gate, mirroring AppSidebar, which links `/projects` for
  // everyone. It must not depend on the scope's project: with `g p` retired,
  // the palette is the only way to reach the list, including from a session
  // that has never opened a project.
  entries.push(
    ...fromSidebar('user', [
      { to: p('/projects'), label: t('sidebar.projects'), icon: FolderKanban, end: true },
    ]),
  )

  // Personal pages — hidden for users who are customers in every project,
  // matching what AppSidebar does.
  if (!isCustomerOnly(user)) {
    entries.push(...fromSidebar('user', userNavItems(t)))

    // The Agents workspace has no sidebar entry (it is a full-width page with
    // its own rail), so no builder in `@/utils/sidebarNav` yields it and the
    // palette needs a hand-written one (docs/claude/adding-a-page.md, step 2).
    if (agentPages) {
      entries.push({
        id: `user:${AGENT_WORKSPACE_PATH}`,
        label: t('agentWorkspace.title'),
        icon: Bot,
        group: 'user',
        target: { kind: 'route', to: AGENT_WORKSPACE_PATH },
      })
    }
  }

  entries.push(...fromSidebar('preferences', preferencesNavItems(t, { assistantSkills: isSystemAdmin(user) })))

  // System Settings — system admins only.
  if (isSystemAdmin(user)) {
    entries.push(...fromSidebar('admin', systemSettingsNavItems(t, { agentEnv: agentsEnabled })))
  }

  for (const ns of namespaces) {
    entries.push({
      id: `namespace:${ns.slug}`,
      label: t('palette.nav.switchToNamespace', { name: ns.display_name }),
      icon: Building2,
      group: 'namespace',
      target: { kind: 'namespace', slug: ns.slug },
      namespace: { slug: ns.slug, icon: ns.icon, color: ns.color },
    })

    // Settings under exactly the condition AppSidebar puts on its settings
    // gear: the default namespace has no settings page.
    if (!ns.is_default) {
      entries.push({
        id: `namespace:${ns.slug}:settings`,
        label: t('palette.nav.namespaceSettings', { name: ns.display_name }),
        icon: Settings,
        group: 'namespace',
        target: { kind: 'route', to: `/${toSegment(ns.slug)}/settings` },
        namespace: { slug: ns.slug, icon: ns.icon, color: ns.color },
      })
    }
  }

  return entries
}
