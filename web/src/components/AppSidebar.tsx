import { NavLink, useLocation } from 'react-router-dom'
import { useEffect, useId, useRef } from 'react'
import { useTranslation } from 'react-i18next'
import { useAuth } from '@/contexts/AuthContext'
import { useSidebar } from '@/contexts/SidebarContext'
import { useNavigationGuard } from '@/contexts/NavigationGuardContext'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { useScope } from '@/hooks/useScope'
import { ScopeSwitcher } from '@/components/ScopeSwitcher'
import { useInboxCount } from '@/hooks/useInbox'
import { useLoomSettings, useNeedsYouCount } from '@/hooks/useAgentSession'
import { useWaitingAgentChatCount, useWaitingChatCount } from '@/hooks/useAssistant'
import { useDockHalves } from '@/hooks/useDock'
import { SM_MEDIA_QUERY, useMediaQuery } from '@/hooks/useMediaQuery'
import { usePageScrollLock } from '@/hooks/usePageScrollLock'
import { useRevealActiveNavRow } from '@/hooks/useRevealActiveNavRow'
import { placeSidebarTooltip, SIDEBAR_COLUMN_CLASS, SIDEBAR_SCROLL_CLASS, SIDEBAR_TOOLTIP_CLASS } from '@/components/ui/sidebarFrame'
import { AGENT_WORKSPACE_PATH } from '@/utils/agentWorkspace'
import { sumBadge } from '@/utils/needsYou'
import { isScopeSwitch } from '@/utils/scope'
import { isCustomerOnly as isCustomerOnlyUser, scopedNavItems, userNavItems } from '@/utils/sidebarNav'
import type { ScopedNavItem, SidebarNavItem } from '@/utils/sidebarNav'
import {
  FolderKanban,
  PanelLeftClose,
  PanelLeftOpen,
} from 'lucide-react'

interface AppSidebarProps {
  /** Render only the mobile overlay (used in AppShell for global availability) */
  mobileOnly?: boolean
}

interface NavItem extends SidebarNavItem {
  badge?: number
}

/**
 * A project-only page while Project is All: greyed out and not a link, with
 * the reason on hover. A `role="link"` span (no `href`, not focusable) keeps
 * the entry in the accessibility tree as a disabled link named by its label,
 * described by the hint. The tooltip is `aria-hidden`, so it adds nothing to
 * the name; collapsed, the label has its own `sr-only` span for the name.
 */
function DisabledNavItem({ item, showLabels }: { item: ScopedNavItem; showLabels: boolean }) {
  const { t } = useTranslation()
  const hintId = useId()

  return (
    <li>
      <span
        role="link"
        aria-disabled="true"
        aria-describedby={hintId}
        onMouseEnter={placeSidebarTooltip}
        className={`group/nav relative flex items-center gap-3 rounded-md text-sm font-medium min-w-0 cursor-not-allowed text-gray-400 dark:text-gray-600 ${
          !showLabels ? 'justify-center px-0 py-2' : 'px-3 py-2'
        }`}
      >
        <item.icon className="h-5 w-5 shrink-0" />
        {showLabels ? (
          <span className="flex-1 truncate">{item.label}</span>
        ) : (
          <span className="sr-only">{item.label}</span>
        )}
        <span
          aria-hidden="true"
          className={SIDEBAR_TOOLTIP_CLASS}
        >
          {!showLabels && <span className="block">{item.label}</span>}
          <span id={hintId}>{t('sidebar.pickProject')}</span>
        </span>
      </span>
    </li>
  )
}

export function AppSidebar({ mobileOnly }: AppSidebarProps) {
  const { t } = useTranslation()
  const { p } = useNamespacePath()
  const { scope } = useScope()
  const { collapsed, toggleCollapsed, mobileOpen, closeMobile } = useSidebar('app')
  const { guardRef, guardedNavigate } = useNavigationGuard()
  const location = useLocation()
  const { data: inboxCount } = useInboxCount()
  const needsYouCount = useNeedsYouCount()
  const { assistant } = useDockHalves()
  const waitingChatCount = useWaitingChatCount(assistant)
  const waitingAgentChatCount = useWaitingAgentChatCount(assistant)
  const { user } = useAuth()

  // Hide inbox/watchlist/feed when user is a customer in ALL their projects
  const isCustomerOnly = isCustomerOnlyUser(user)

  // A scope switch (Namespace/Project dropdown) navigates with a marker in the
  // location state; the menu stays open across it so the user sees the new
  // scope's nav. The marker is read through a ref, not the effect's deps: a
  // later setSearchParams(..., { replace: true }) clears the state without
  // changing the pathname and must not close the menu.
  const scopeSwitchRef = useRef<boolean>(false)
  scopeSwitchRef.current = isScopeSwitch(location.state)

  // The mobile menu covers the page, which must not scroll behind it. Only the instance that renders
  // the menu holds the lock, and only while the menu can show (it is sm:hidden).
  const belowSm = !useMediaQuery(SM_MEDIA_QUERY)
  usePageScrollLock(!!mobileOnly && mobileOpen && belowSm)
  const navListRef = useRevealActiveNavRow(!mobileOnly || mobileOpen)

  // Close the mobile sidebar on route change
  useEffect(() => {
    if (scopeSwitchRef.current) return
    closeMobile()
  }, [location.pathname, closeMobile])

  // Nav definitions are shared with the command palette's navigation catalog —
  // see @/utils/sidebarNav. Only the badges are sidebar-specific.
  const { enabled: agentsEnabled } = useLoomSettings()
  const agentPages = agentsEnabled || assistant
  const userNav: NavItem[] = userNavItems(t, { agentWorkspace: agentPages }).map((item) => {
    if (item.to === '/user/inbox') {
      return { ...item, badge: inboxCount && inboxCount > 0 ? inboxCount : undefined }
    }
    if (item.to === '/user/feed') return { ...item, badge: sumBadge(needsYouCount, waitingChatCount) }
    // The agents that need an answer: loom's sessions and the agent chats, not the Assistant's own.
    if (item.to === AGENT_WORKSPACE_PATH) return { ...item, badge: sumBadge(needsYouCount, waitingAgentChatCount) }
    return item
  })

  // One list for the current scope: a project's pages, or under Project = All
  // the namespace's; project-only pages are greyed out, in builder order.
  const scopedNav = scopedNavItems(t, scope, user, agentPages)

  function renderNavItem(item: NavItem, showLabels: boolean, key: string = item.to) {
    return (
      <li key={key}>
        <NavLink
          to={item.to}
          end={item.end}
          onMouseEnter={placeSidebarTooltip}
          onClick={(e) => {
            if (guardRef.current?.()) {
              e.preventDefault()
              guardedNavigate(item.to)
            }
          }}
          className={({ isActive }) =>
            `group/nav relative flex items-center gap-3 rounded-md text-sm font-medium transition-colors min-w-0 ${
              !showLabels ? 'justify-center px-0 py-2' : 'px-3 py-2'
            } ${
              isActive
                ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300'
                : 'text-gray-700 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800'
            }`
          }
        >
          <span className="relative shrink-0">
            <item.icon className="h-5 w-5" />
            {!showLabels && item.badge != null && (
              <span className="absolute -top-1.5 -right-1.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-indigo-600 px-1 text-[10px] font-bold text-white">
                {item.badge > 99 ? '99+' : item.badge}
              </span>
            )}
          </span>
          {showLabels && (
            <>
              <span className="flex-1 truncate">{item.label}</span>
              {item.badge != null && (
                <span className="ml-auto flex h-5 min-w-5 items-center justify-center rounded-full bg-indigo-100 dark:bg-indigo-900/40 px-1.5 text-xs font-medium text-indigo-700 dark:text-indigo-300">
                  {item.badge > 99 ? '99+' : item.badge}
                </span>
              )}
            </>
          )}
          {!showLabels && (
            <span className={SIDEBAR_TOOLTIP_CLASS}>
              {item.label}
            </span>
          )}
        </NavLink>
      </li>
    )
  }

  function renderProjectsLink(showLabels: boolean) {
    // When a project is active: expanded shows icon + Projects + badge right-aligned; collapsed shows full-width badge
    if (scope.projectKey) {
      if (!showLabels) {
        // Collapsed: full-width project key badge
        return (
          <li>
            <NavLink
              to={p('/projects')}
              end
              onMouseEnter={placeSidebarTooltip}
              onClick={(e) => {
                if (guardRef.current?.()) {
                  e.preventDefault()
                  guardedNavigate(p('/projects'))
                }
              }}
              className={({ isActive }) =>
                `group/nav relative flex items-center justify-center rounded-md text-sm font-bold transition-colors min-w-0 px-0 py-2 ${
                  isActive
                    ? 'bg-indigo-200 text-indigo-800 dark:bg-indigo-800/50 dark:text-indigo-200'
                    : 'bg-indigo-100 text-indigo-700 hover:bg-indigo-200 dark:bg-indigo-900/40 dark:text-indigo-300 dark:hover:bg-indigo-800/50'
                }`
              }
            >
              {scope.projectKey}
              <span className={SIDEBAR_TOOLTIP_CLASS}>
                {t('sidebar.projects')}
              </span>
            </NavLink>
          </li>
        )
      }

      // Expanded: icon + Projects text + badge on the right
      return (
        <li>
          <NavLink
            to={p('/projects')}
            end
            onClick={(e) => {
              if (guardRef.current?.()) {
                e.preventDefault()
                guardedNavigate(p('/projects'))
              }
            }}
            className={({ isActive }) =>
              `group/nav relative flex items-center gap-3 rounded-md text-sm font-medium transition-colors min-w-0 px-3 py-2 ${
                isActive
                  ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300'
                  : 'text-gray-700 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800'
              }`
            }
          >
            <FolderKanban className="h-5 w-5 shrink-0" />
            <span className="flex-1 truncate">{t('sidebar.projects')}</span>
            <span className="ml-auto inline-flex items-center justify-center rounded-md bg-indigo-100 dark:bg-indigo-900/40 text-indigo-700 dark:text-indigo-300 text-xs font-bold px-1.5 py-1 shrink-0">
              {scope.projectKey}
            </span>
          </NavLink>
        </li>
      )
    }

    return (
      <li>
        <NavLink
          to={p('/projects')}
          end
          onMouseEnter={placeSidebarTooltip}
          onClick={(e) => {
            if (guardRef.current?.()) {
              e.preventDefault()
              guardedNavigate(p('/projects'))
            }
          }}
          className={({ isActive }) =>
            `group/nav relative flex items-center gap-3 rounded-md text-sm font-medium transition-colors min-w-0 ${
              !showLabels ? 'justify-center px-0 py-2' : 'px-3 py-2'
            } ${
              isActive
                ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300'
                : 'text-gray-700 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800'
            }`
          }
        >
          <FolderKanban className="h-5 w-5 shrink-0" />
          {showLabels && <span className="truncate">{t('sidebar.projects')}</span>}
          {!showLabels && (
            <span className={SIDEBAR_TOOLTIP_CLASS}>
              {t('sidebar.projects')}
            </span>
          )}
        </NavLink>
      </li>
    )
  }

  /** The pages below the scope switcher: the part of the sidebar that scrolls when the window is short. */
  function renderNav(showLabels: boolean) {
    return (
      <>
        {/* User section — hidden when user is customer in all projects */}
        {!isCustomerOnly && (
          <>
            <ul className="space-y-1">
              {userNav.map((item) => renderNavItem(item, showLabels))}
            </ul>

            {/* Separator */}
            <div className="border-t border-gray-200 dark:border-gray-700 my-2" />
          </>
        )}

        {/* Projects section */}
        <ul className="space-y-1">
          {renderProjectsLink(showLabels)}
        </ul>

        {/* The current scope's pages */}
        {scopedNav.length > 0 && (
          <ul className="space-y-1 mt-1">
            {/* Keyed by page: every disabled entry has `to: ''`. */}
            {scopedNav.map((item) =>
              item.disabled ? (
                <DisabledNavItem key={item.page} item={item} showLabels={showLabels} />
              ) : (
                renderNavItem(item, showLabels, item.page)
              ),
            )}
          </ul>
        )}
      </>
    )
  }

  if (mobileOnly) {
    // Render only the mobile dropdown overlay (used in AppShell for global availability)
    return (
      <>
        {mobileOpen && (
          <div className="fixed inset-0 z-40 bg-black/30 sm:hidden" onClick={closeMobile}>
            {/* No taller than the screen below the top bar: the list of pages scrolls inside it, under the
                scope dropdowns, which a scrolling box would clip. */}
            <nav
              className="absolute ltr:right-[max(1rem,var(--safe-right))] rtl:left-[max(1rem,var(--safe-left))] top-(--app-header-h) flex max-h-[calc(100dvh-var(--app-header-h)-1rem-var(--safe-bottom))] w-72 max-w-[calc(100vw-2rem)] flex-col bg-white dark:bg-gray-800 rounded-lg shadow-lg border border-gray-200 dark:border-gray-700 p-2"
              onClick={(e) => e.stopPropagation()}
            >
              <ScopeSwitcher showLabels />
              <div ref={navListRef} className={SIDEBAR_SCROLL_CLASS}>{renderNav(true)}</div>
            </nav>
          </div>
        )}
      </>
    )
  }

  return (
    <>
      {/* Desktop sidebar */}
      <nav
        data-testid="app-sidebar"
        data-app-sidebar
        className={`hidden sm:block shrink-0 sticky-below-header z-36 transition-all duration-200 ${
          collapsed ? 'w-14' : 'w-48'
        }`}
      >
        <div className={SIDEBAR_COLUMN_CLASS}>
          <ScopeSwitcher showLabels={!collapsed} />
          <div ref={navListRef} className={SIDEBAR_SCROLL_CLASS}>
            {renderNav(!collapsed)}
          </div>

          <div
            className={`mt-4 shrink-0 border-t border-gray-200 pt-4 dark:border-gray-700 ${
              collapsed ? 'flex justify-center' : ''
            }`}
          >
            <button
              onClick={toggleCollapsed}
              className={`group/toggle relative flex items-center gap-3 rounded-md text-sm font-medium text-gray-500 transition-colors hover:bg-gray-100 hover:text-gray-700 dark:text-gray-400 dark:hover:bg-gray-800 dark:hover:text-gray-300 min-w-0 ${
                collapsed ? 'justify-center px-0 py-2 w-full' : 'px-3 py-2 w-full'
              }`}
              aria-label={collapsed ? t('sidebar.expand') : t('sidebar.collapse')}
            >
              {collapsed ? (
                <PanelLeftOpen className="h-5 w-5 shrink-0" />
              ) : (
                <>
                  <PanelLeftClose className="h-5 w-5 shrink-0" />
                  <span className="truncate">{t('sidebar.collapse')}</span>
                </>
              )}
              {collapsed && (
                <span className="pointer-events-none absolute left-full ml-2 rounded bg-gray-900 px-2 py-1 text-xs whitespace-nowrap text-white opacity-0 transition-opacity group-hover/toggle:opacity-100 dark:bg-gray-700 z-50">
                  {t('sidebar.expand')}
                </span>
              )}
            </button>
          </div>
        </div>
      </nav>
    </>
  )
}
