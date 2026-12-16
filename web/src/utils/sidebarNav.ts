/**
 * Shared sidebar navigation definitions.
 *
 * `AppSidebar`, `PreferencesSidebar` and `SystemSettingsSidebar` all render
 * from these builders (`userNavItems`, `scopedNavItems`, `preferencesNavItems`,
 * `systemSettingsNavItems`), and so does the command palette's navigation
 * catalog (`@/utils/navigationCatalog`). Adding a page to a sidebar is
 * therefore a single edit here — the palette picks it up for free.
 *
 * Every builder takes `t` as a parameter instead of holding translated strings
 * at module scope (see CLAUDE.md: display strings must not live in module-level
 * arrays, because `t` is only available at render time).
 *
 * This module must stay free of `@/api/client` — it is imported by units that
 * run under Vitest without a DOM.
 */
import {
  Inbox,
  Rss,
  BotMessageSquare,
  Bookmark,
  Headphones,
  LayoutDashboard,
  ClipboardList,
  SquareStack,
  Target,
  CircleDot,
  GitPullRequest,
  CirclePlay,
  Route,
  Settings,
  User,
  Palette,
  Bell,
  Lock,
  Users,
  Key,
  Plug,
  ToggleRight,
  FolderGit2,
  Bot,
  Sparkles,
  Tags,
  KeyRound,
  Network,
  ScrollText,
  UserCog,
} from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { AGENT_WORKSPACE_PATH } from '@/utils/agentWorkspace'
import { projectPath } from '@/utils/globalView'
import { scopePath } from '@/utils/scope'
import type { Scope, ScopePage } from '@/utils/scope'

/**
 * Minimal shape of i18next's `t`. Keeping it structural lets the pure units be
 * tested with a plain function and no i18n bootstrap.
 */
export type Translate = (key: string, params?: Record<string, unknown>) => string

export interface SidebarNavItem {
  /** Absolute path to navigate to */
  to: string
  /** Translated label */
  label: string
  icon: LucideIcon
  /** `end` prop for NavLink active matching */
  end: boolean
}

/** The subset of the authenticated user these gates depend on. */
export interface NavUser {
  global_role?: string
  portal_projects?: { project_key: string }[]
  total_project_count?: number
}

/** True when the user is a Weaver system administrator. */
export function isSystemAdmin(user: NavUser | null | undefined): boolean {
  return user?.global_role === 'admin'
}

/**
 * True when the user is a customer in *every* project they can see, in which
 * case Inbox/Watchlist/Feed are hidden entirely.
 */
export function isCustomerOnly(user: NavUser | null | undefined): boolean {
  const portalCount = user?.portal_projects?.length ?? 0
  const totalCount = user?.total_project_count ?? 0
  return portalCount > 0 && portalCount === totalCount && !isSystemAdmin(user)
}

/**
 * True when the user's role in `projectKey` is customer, in which case Support
 * is the only project section they may open.
 */
export function isCustomerProject(user: NavUser | null | undefined, projectKey: string | undefined): boolean {
  if (!projectKey) return false
  return !isSystemAdmin(user) && (user?.portal_projects ?? []).some((pp) => pp.project_key === projectKey)
}

/**
 * Personal pages: Inbox, Watchlist, Feed. Hidden when `isCustomerOnly`. `opts.agentWorkspace` adds the
 * Agent workspace, for a user who has agents (loom is on) or the assistant, whose agent chats it lists.
 */
export function userNavItems(t: Translate, opts: { agentWorkspace?: boolean } = {}): SidebarNavItem[] {
  return [
    { to: '/user/inbox', label: t('user.sidebar.inbox'), icon: Inbox, end: true },
    { to: '/user/watchlist', label: t('user.sidebar.watchlist'), icon: Bookmark, end: false },
    { to: '/user/feed', label: t('user.sidebar.feed'), icon: Rss, end: false },
    ...(opts.agentWorkspace
      ? [{ to: AGENT_WORKSPACE_PATH, label: t('agentWorkspace.title'), icon: BotMessageSquare, end: false }]
      : []),
  ]
}

/**
 * Heading of the namespace-level pages: "All namespaces" in `d`, else the
 * namespace's display name (its URL segment while the namespace list loads).
 * Decided on the URL segment, not on `activeNamespace`, which is null until the
 * list has loaded and would show "All namespaces" for a namespace page.
 */
export function namespaceSectionLabel(t: Translate, segment: string, displayName?: string): string {
  return segment === 'd' ? t('sidebar.allNamespaces') : displayName || segment
}

/** An entry of the scoped list: one page in the current namespace/project scope. */
export interface ScopedNavItem extends SidebarNavItem {
  /** Stable key: the page this entry opens, or `support` for a customer's only entry. */
  page: ScopePage | 'support'
  /** A project-only page while Project is All: shown greyed out, never linked; `to` is ''. */
  disabled: boolean
}

/** The scoped list in display order; Agents is added only while loom is on. */
const SCOPED_PAGES: { page: ScopePage; labelKey: string; icon: LucideIcon; end: boolean }[] = [
  { page: 'overview', labelKey: 'sidebar.overview', icon: LayoutDashboard, end: true },
  { page: 'graph', labelKey: 'sidebar.graph', icon: Network, end: false },
  { page: 'items', labelKey: 'sidebar.items', icon: ClipboardList, end: false },
  { page: 'milestones', labelKey: 'sidebar.milestones', icon: Target, end: false },
  { page: 'issues', labelKey: 'sidebar.issues', icon: CircleDot, end: false },
  { page: 'pull-requests', labelKey: 'sidebar.pullRequests', icon: GitPullRequest, end: false },
  { page: 'ci', labelKey: 'sidebar.ci', icon: CirclePlay, end: false },
  { page: 'repositories', labelKey: 'sidebar.repositories', icon: FolderGit2, end: false },
  { page: 'agents', labelKey: 'sidebar.agents', icon: Bot, end: false },
  { page: 'queues', labelKey: 'sidebar.queues', icon: SquareStack, end: false },
  { page: 'workflows', labelKey: 'sidebar.workflows', icon: Route, end: false },
  { page: 'settings', labelKey: 'sidebar.settings', icon: Settings, end: false },
]

/**
 * Pages that exist only inside a project. Under Project = All they are listed
 * but disabled, Settings included although `scopePath` has a namespace
 * settings page: that one is reached from the namespace switcher.
 */
const PROJECT_ONLY_PAGES: ScopePage[] = ['overview', 'issues', 'pull-requests', 'queues', 'workflows', 'settings']

/**
 * The sidebar's and the palette's one list of pages for a scope: a project's
 * pages, or under Project = All the namespace's (or Global's), with the
 * project-only pages disabled. Paths come from `scopePath`. A customer in the
 * scope's project gets Support and nothing else; a customer-only user gets no
 * list under All. Agents is listed only when `agentsEnabled` (the loom
 * integration is on, or the user has the assistant, whose agent chats it lists).
 */
export function scopedNavItems(
  t: Translate,
  scope: Scope,
  user: NavUser | null | undefined,
  agentsEnabled = false,
): ScopedNavItem[] {
  if (isCustomerProject(user, scope.projectKey ?? undefined)) {
    return [
      {
        page: 'support',
        to: `${projectPath(scope.namespace, scope.projectKey as string)}/support`,
        label: t('sidebar.support'),
        icon: Headphones,
        end: false,
        disabled: false,
      },
    ]
  }
  if (!scope.projectKey && isCustomerOnly(user)) return []
  return SCOPED_PAGES.filter(({ page }) => agentsEnabled || page !== 'agents').map(({ page, labelKey, icon, end }) => {
    // Disabled iff there is no path, so `to === ''` never makes an enabled link.
    const projectOnlyUnderAll = !scope.projectKey && PROJECT_ONLY_PAGES.includes(page)
    const path = projectOnlyUnderAll ? null : scopePath(scope, page)
    return { page, to: path ?? '', label: t(labelKey), icon, end, disabled: path === null }
  })
}

/**
 * User Preferences pages. Available to every signed-in user, except Assistant
 * skills, which `opts.assistantSkills` adds for system admins (the assistant
 * is not open to anyone else).
 */
export function preferencesNavItems(t: Translate, opts: { assistantSkills?: boolean } = {}): SidebarNavItem[] {
  const base = '/preferences'
  return [
    { to: `${base}/profile`, label: t('preferences.sidebar.profile'), icon: User, end: false },
    { to: `${base}/general`, label: t('preferences.sidebar.general'), icon: Settings, end: false },
    { to: `${base}/appearance`, label: t('preferences.sidebar.appearance'), icon: Palette, end: false },
    { to: `${base}/notifications`, label: t('preferences.sidebar.notifications'), icon: Bell, end: false },
    { to: `${base}/authentication`, label: t('preferences.sidebar.authentication'), icon: Lock, end: false },
    ...(opts.assistantSkills
      ? [{ to: `${base}/assistant-skills`, label: t('preferences.sidebar.assistantSkills'), icon: Sparkles, end: false }]
      : []),
  ]
}

/**
 * System Settings sections. System admins only — see `isSystemAdmin`. `agentEnv` adds the Agent
 * environment page, which only means something while the loom integration is on.
 */
export function systemSettingsNavItems(t: Translate, opts: { agentEnv?: boolean } = {}): SidebarNavItem[] {
  const base = '/admin'
  return [
    { to: `${base}/general`, label: t('admin.sidebar.general'), icon: Settings, end: false },
    { to: `${base}/directory`, label: t('admin.sidebar.directory'), icon: Users, end: false },
    { to: `${base}/workflows`, label: t('admin.sidebar.workflows'), icon: Route, end: false },
    { to: `${base}/authentication`, label: t('admin.sidebar.authentication'), icon: Lock, end: false },
    { to: `${base}/api-keys`, label: t('admin.sidebar.apiKeys'), icon: Key, end: false },
    { to: `${base}/integrations`, label: t('admin.sidebar.integrations'), icon: Plug, end: false },
    { to: `${base}/repositories`, label: t('admin.sidebar.repositories'), icon: FolderGit2, end: false },
    { to: `${base}/features`, label: t('admin.sidebar.features'), icon: ToggleRight, end: false },
    { to: `${base}/labels`, label: t('admin.sidebar.labels'), icon: Tags, end: false },
    ...(opts.agentEnv
      ? [{ to: `${base}/agent-env`, label: t('admin.sidebar.agentEnv'), icon: KeyRound, end: false }]
      : []),
    { to: `${base}/assistant-skills`, label: t('admin.sidebar.assistantSkills'), icon: Sparkles, end: false },
    { to: `${base}/assistant-agents`, label: t('admin.sidebar.assistantAgents'), icon: UserCog, end: false },
    { to: `${base}/logs`, label: t('admin.sidebar.logs'), icon: ScrollText, end: false },
  ]
}
