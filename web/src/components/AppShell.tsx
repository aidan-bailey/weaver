import { Outlet, useNavigate, useMatch } from 'react-router-dom'

import { useTranslation } from 'react-i18next'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { Settings, UserCog, Menu, HelpCircle, Inbox, LogOut, Search, Home, Sparkles, Bot } from 'lucide-react'
import { useAuth } from '@/contexts/AuthContext'
import { useSidebar } from '@/contexts/SidebarContext'
import { useNavigationGuard } from '@/contexts/NavigationGuardContext'
import { useProject } from '@/hooks/useProjects'
import { useScope } from '@/hooks/useScope'
import { useLastProjectKey, clearLastProjectKey } from '@/hooks/useLastProjectKey'
import { getRememberedScope, rememberScope } from '@/hooks/useRememberedScope'
import { Avatar } from '@/components/ui/Avatar'
import { ProjectKeyBadge } from '@/components/ui/ProjectKeyBadge'
import { useState, useRef, useEffect, useLayoutEffect } from 'react'
import { useKeyboardShortcutContext } from '@/contexts/KeyboardShortcutContext'
import { useKeyboardShortcut } from '@/hooks/useKeyboardShortcut'
import { KeyboardShortcutsModal } from '@/components/KeyboardShortcutsModal'
import { CommandPalette } from '@/components/CommandPalette'
import { WelcomeModal } from '@/components/WelcomeModal'
import { usePreference, useSetPreference } from '@/hooks/usePreferences'
import { useBrand } from '@/contexts/BrandContext'
import { useLayout } from '@/contexts/LayoutContext'
import { useInboxCount } from '@/hooks/useInbox'
import { PoweredByFooter } from '@/components/PoweredByFooter'
import { AppSidebar } from '@/components/AppSidebar'
import { DockProvider } from '@/contexts/DockContext'
import { ScreensProvider } from '@/contexts/ScreensContext'
import { useDockActions, useDockFrame, useDockHalves } from '@/hooks/useDock'
import { usePageTitle } from '@/hooks/usePageTitle'
import { useNeedsYouCount } from '@/hooks/useAgentSession'
import { useWaitingChatCount } from '@/hooks/useAssistant'
import { Dock } from '@/components/dock/Dock'

export function AppShell() {
  return (
    <DockProvider>
      <ScreensProvider>
        <AppShellContent />
      </ScreensProvider>
    </DockProvider>
  )
}

function AppShellContent() {
  const { t } = useTranslation()
  const { brandName } = useBrand()
  const { containerClass } = useLayout()
  const { user, logout } = useAuth()
  const navigate = useNavigate()
  const { guardedNavigate } = useNavigationGuard()
  const { toggleMobileOpen } = useSidebar()
  const [menuOpen, setMenuOpen] = useState(false)
  const [shortcutsOpen, setShortcutsOpen] = useState(false)
  const [searchOpen, setSearchOpen] = useState(false)
  const [welcomeOpen, setWelcomeOpen] = useState(false)
  const menuRef = useRef<HTMLDivElement>(null)
  const menuButtonRef = useRef<HTMLButtonElement>(null)

  const { data: welcomeDismissed, isSuccess: welcomeLoaded, isError: welcomeNotFound } = usePreference<boolean>('welcome_dismissed')
  const { mutate: savePref } = useSetPreference()

  // Show welcome modal on first load if not dismissed
  const [welcomeAutoShown, setWelcomeAutoShown] = useState(false)
  useEffect(() => {
    if (!welcomeAutoShown && (welcomeLoaded || welcomeNotFound)) {
      setWelcomeAutoShown(true)
      if (welcomeDismissed !== true) {
        setWelcomeOpen(true)
      }
    }
  }, [welcomeLoaded, welcomeNotFound, welcomeAutoShown, welcomeDismissed])

  const { data: inboxCount } = useInboxCount()

  // Hide inbox/watchlist/feed when user is a customer in ALL their projects
  const portalCount = user?.portal_projects?.length ?? 0
  const totalCount = user?.total_project_count ?? 0
  const isCustomerOnly = portalCount > 0 && portalCount === totalCount && user?.global_role !== 'admin'

  const { p } = useNamespacePath()
  const projectMatch = useMatch('/:namespace/projects/:projectKey/*')
  const adminMatch = useMatch('/admin/*')
  const preferencesMatch = useMatch('/preferences/*')
  const routeProjectKey = projectMatch?.params.projectKey
  const lastProjectKey = useLastProjectKey() ?? undefined
  const activeProjectKey = routeProjectKey ?? lastProjectKey
  const { scope } = useScope()

  // Customer projects are blocked by the ExcludeCustomer middleware on /api/v1/projects/:key,
  // so resolving them via useProject would return 403 and cause the clear-on-error effect
  // below to wipe the remembered project. Short-circuit those via portal_projects instead.
  const customerActiveProject = activeProjectKey
    ? (user?.portal_projects ?? []).find((pp) => pp.project_key === activeProjectKey)
    : undefined
  const { data: fetchedActiveProject, error: activeProjectError } = useProject(
    customerActiveProject ? '' : (activeProjectKey ?? '')
  )
  const activeProject = customerActiveProject
    ? { key: customerActiveProject.project_key, name: customerActiveProject.project_name }
    : fetchedActiveProject
  // The label follows the URL's scope, so it never names a project the page isn't in.
  const labelProject = scope.projectKey && activeProject?.key === scope.projectKey ? activeProject : undefined

  // The project comes from the URL alone: on a user page the scope is only remembered, and the inbox is no project's.
  usePageTitle(adminMatch ? t('admin.title') : preferencesMatch ? t('preferences.navTitle') : routeProjectKey)

  // If the remembered project no longer exists (e.g. deleted or DB reset), clear
  // the stored key so the sidebar and top bar don't show a stale reference.
  // Skip this for customer projects — we didn't fetch them, so there's no error to act on.
  useEffect(() => {
    if (routeProjectKey || !lastProjectKey || customerActiveProject || !activeProjectError) return
    const status = (activeProjectError as { response?: { status?: number } })?.response?.status
    if (status === 404 || status === 403) {
      clearLastProjectKey()
      // The remembered scope names the same dead project, which would keep the
      // sidebar listing its pages on user pages.
      const remembered = getRememberedScope()
      if (remembered.projectKey === lastProjectKey) {
        rememberScope({ namespace: remembered.namespace, projectKey: null })
      }
    }
  }, [routeProjectKey, lastProjectKey, customerActiveProject, activeProjectError])

  useEffect(() => {
    if (!menuOpen) return
    const onMouseDown = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        setMenuOpen(false)
      }
    }
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      setMenuOpen(false)
      menuButtonRef.current?.focus()
    }
    document.addEventListener('mousedown', onMouseDown)
    document.addEventListener('keydown', onKeyDown)
    return () => {
      document.removeEventListener('mousedown', onMouseDown)
      document.removeEventListener('keydown', onKeyDown)
    }
  }, [menuOpen])

  // Sequential combos: g-i (inbox), g-o (project items)
  // useLayoutEffect ensures combos are registered before paint, so keyboard
  // shortcuts are available as soon as the UI is visible (prevents flaky E2E tests).
  const { registerSequentialCombo } = useKeyboardShortcutContext()
  useLayoutEffect(() => {
    return registerSequentialCombo({
      id: 'go-to-inbox',
      keys: ['g', 'i'],
      callback: () => guardedNavigate('/user/inbox'),
    })
  }, [guardedNavigate, registerSequentialCombo])
  useLayoutEffect(() => {
    if (!activeProjectKey) return
    return registerSequentialCombo({
      id: 'go-to-items',
      keys: ['g', 'o'],
      callback: () => guardedNavigate(p(`/projects/${activeProjectKey}/items`)),
    })
    // `p` must be in deps: it changes only when the user switches namespaces
    // (see useNamespacePath), and without it the callback closes over the
    // previous namespace's segment and routes to the wrong URL (TF-345).
  }, [activeProjectKey, p, guardedNavigate, registerSequentialCombo])

  // Cmd+K on macOS, Ctrl+K elsewhere — `ctrlKey` in useKeyboardShortcut matches
  // either. Closing on a second press is handled inside the palette's input,
  // because the global layer is muted while a modal is open.
  useKeyboardShortcut({ key: 'k', ctrlKey: true }, () => setSearchOpen(true))

  useKeyboardShortcut({ key: '?' }, () => setShortcutsOpen(true))
  useKeyboardShortcut({ key: ',', ctrlKey: true }, () => guardedNavigate('/preferences'))

  // The one dock: Ctrl+. shows (or closes) its assistant view, Ctrl+; its agent view, Ctrl+/ its
  // list of chats and agents, opening the dock first when it is closed. Each works from the dock's own
  // inputs too, so the same key closes it.
  const dockHalves = useDockHalves()
  const dockFrame = useDockFrame()
  const dockActions = useDockActions()
  const assistantPressed = dockFrame.open && dockFrame.view === 'assistant'
  const agentPressed = dockFrame.open && dockFrame.view === 'agent'
  const needsYouCount = useNeedsYouCount()
  const waitingChatCount = useWaitingChatCount(dockHalves.assistant)
  useKeyboardShortcut({ key: '.', ctrlKey: true, allowInInput: true }, dockActions.toggleAssistant, dockHalves.assistant)
  useKeyboardShortcut({ key: ';', ctrlKey: true, allowInInput: true }, dockActions.toggleAgents, dockHalves.agents)
  useKeyboardShortcut({ key: '/', ctrlKey: true, allowInInput: true }, dockActions.toggleList, dockHalves.assistant || dockHalves.agents)

  // Wait for logout before leaving: while the user is still set, the login page sends them back.
  const handleLogout = async () => {
    await logout()
    navigate('/login')
  }

  return (
    <div className="min-h-dvh flex flex-col bg-gray-50 dark:bg-gray-900">
      <nav className="sticky top-0 z-40 pt-(--safe-top) bg-white dark:bg-gray-900 border-b border-gray-200 dark:border-gray-700">
        <div className={containerClass(true)}>
          <div className="flex justify-between gap-2 h-14 relative">
            <div className="flex items-center gap-6 min-w-0">
              {/* Desktop: always show brand name */}
              <button onClick={() => guardedNavigate(p('/projects'))} className="hidden sm:block text-lg font-bold text-indigo-600 dark:text-indigo-400 shrink-0">
                {brandName}
              </button>
              {/* Mobile: home icon + project key when any project active, brand when none */}
              {labelProject ? (
                <div className="flex sm:hidden items-center gap-1 min-w-0">
                  {/* The narrowest phones have no room for it beside the key; the menu lists Projects too. */}
                  <button
                    onClick={() => guardedNavigate(p('/projects'))}
                    className="-ml-1.5 max-[375px]:hidden p-1.5 rounded-md text-indigo-600 dark:text-indigo-400 hover:bg-gray-100 dark:hover:bg-gray-800 shrink-0"
                    aria-label={t('nav.home')}
                  >
                    <Home className="h-5 w-5" />
                  </button>
                  <ProjectKeyBadge size="nav-mobile">{labelProject.key}</ProjectKeyBadge>
                </div>
              ) : (
                <button onClick={() => guardedNavigate(p('/projects'))} className="sm:hidden text-lg font-bold text-indigo-600 dark:text-indigo-400 min-w-0 truncate">
                  {brandName}
                </button>
              )}
              {adminMatch ? (
                <div className="hidden sm:flex items-center gap-2.5 min-w-0">
                  <Settings className="h-5 w-5 text-gray-500 dark:text-gray-400 shrink-0" />
                  <span className="text-base font-semibold text-gray-900 dark:text-gray-100">{t('admin.title')}</span>
                </div>
              ) : preferencesMatch ? (
                <div className="hidden sm:flex items-center gap-2.5 min-w-0">
                  <UserCog className="h-5 w-5 text-gray-500 dark:text-gray-400 shrink-0" />
                  <span className="text-base font-semibold text-gray-900 dark:text-gray-100 truncate">{t('preferences.navTitle')}</span>
                </div>
              ) : labelProject ? (
                <div className="hidden sm:flex items-center gap-2.5 min-w-0" data-testid="scope-project-label">
                  <ProjectKeyBadge size="nav">{labelProject.key}</ProjectKeyBadge>
                  <span className="text-base font-semibold text-gray-900 dark:text-gray-100 truncate">
                    {labelProject.name}
                  </span>
                </div>
              ) : null}
            </div>
            <div className="relative flex items-center sm:gap-2 shrink-0" ref={menuRef}>
              <button
                onClick={() => setSearchOpen(true)}
                className="p-2 rounded-md text-gray-500 hover:bg-gray-100 dark:text-gray-400 dark:hover:bg-gray-800"
                aria-label={t('nav.search')}
              >
                <Search className="h-5 w-5" />
              </button>
              {!isCustomerOnly && (
                <button
                  onClick={() => guardedNavigate('/user/inbox')}
                  className="relative p-2 rounded-md text-gray-500 hover:bg-gray-100 dark:text-gray-400 dark:hover:bg-gray-800"
                  aria-label={t('inbox.title')}
                >
                  <Inbox className="h-5 w-5" />
                  {inboxCount != null && inboxCount > 0 && (
                    <span className="absolute -top-0.5 -right-0.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-indigo-600 px-1 text-[10px] font-bold text-white">
                      {inboxCount > 99 ? '99+' : inboxCount}
                    </span>
                  )}
                </button>
              )}
              {dockHalves.agents && (
                <button
                  onClick={dockActions.toggleAgents}
                  className={`relative p-2 rounded-md ${agentPressed ? 'bg-indigo-50 text-indigo-600 dark:bg-indigo-900/30 dark:text-indigo-300' : 'text-gray-500 hover:bg-gray-100 dark:text-gray-400 dark:hover:bg-gray-800'}`}
                  aria-label={t('agentDock.toggle')}
                  aria-pressed={agentPressed}
                  data-testid="agent-dock-toggle"
                >
                  <Bot className="h-5 w-5" />
                  {needsYouCount !== undefined && needsYouCount > 0 && (
                    <span className="absolute -top-0.5 -right-0.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-indigo-600 px-1 text-[10px] font-bold text-white">
                      {needsYouCount > 99 ? '99+' : needsYouCount}
                    </span>
                  )}
                </button>
              )}
              {dockHalves.assistant && (
                <button
                  onClick={dockActions.toggleAssistant}
                  className={`relative p-2 rounded-md ${assistantPressed ? 'bg-indigo-50 text-indigo-600 dark:bg-indigo-900/30 dark:text-indigo-300' : 'text-gray-500 hover:bg-gray-100 dark:text-gray-400 dark:hover:bg-gray-800'}`}
                  aria-label={t('assistant.open')}
                  aria-pressed={assistantPressed}
                  data-testid="assistant-toggle"
                >
                  <Sparkles className="h-5 w-5" />
                  {waitingChatCount !== undefined && waitingChatCount > 0 && (
                    <span
                      data-testid="assistant-waiting-count"
                      className="absolute -top-0.5 -right-0.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-indigo-600 px-1 text-[10px] font-bold text-white"
                    >
                      {waitingChatCount > 99 ? '99+' : waitingChatCount}
                    </span>
                  )}
                </button>
              )}
              <button
                onClick={toggleMobileOpen}
                className="sm:hidden p-2 rounded-md text-gray-500 hover:bg-gray-100 dark:text-gray-400 dark:hover:bg-gray-800"
                aria-label={t('sidebar.menu')}
              >
                <Menu className="h-5 w-5" />
              </button>
              <div className="hidden sm:block w-px h-5 bg-gray-200 dark:bg-gray-700 mx-1" />
              <button
                ref={menuButtonRef}
                onClick={() => setMenuOpen(!menuOpen)}
                aria-label={user?.display_name}
                aria-expanded={menuOpen}
                className="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300 hover:text-gray-900 dark:hover:text-gray-100"
              >
                <Avatar name={user?.display_name ?? ''} avatarUrl={user?.avatar_url} size="sm" />
                <span className="hidden lg:block max-w-48 xl:max-w-80 truncate">{user?.display_name}</span>
              </button>
              {menuOpen && (
                <div className="absolute end-0 top-full mt-1 w-max min-w-48 max-w-64 bg-white/95 dark:bg-gray-800/95 sm:bg-white/40 sm:dark:bg-gray-800/40 backdrop-blur-sm rounded-md shadow-lg border border-gray-200 dark:border-gray-600 py-1 z-50">
                  <div className="px-4 py-2 text-xs text-gray-500 dark:text-gray-400 border-b border-gray-100 dark:border-gray-700 wrap-anywhere">
                    {user?.email}
                  </div>
                  <button
                    onClick={() => { setMenuOpen(false); guardedNavigate('/preferences') }}
                    className="w-full text-start px-4 py-2 text-sm text-gray-700 dark:text-gray-300 hover:bg-gray-100 dark:hover:bg-gray-700 flex items-center gap-2"
                  >
                    <UserCog className="h-4 w-4 text-gray-400 dark:text-gray-500" />
                    {t('nav.preferences')}
                  </button>
                  {user?.global_role === 'admin' && (
                    <button
                      onClick={() => { setMenuOpen(false); guardedNavigate('/admin') }}
                      className="w-full text-start px-4 py-2 text-sm text-gray-700 dark:text-gray-300 hover:bg-gray-100 dark:hover:bg-gray-700 flex items-center gap-2"
                    >
                      <Settings className="h-4 w-4 text-gray-400 dark:text-gray-500" />
                      {t('nav.systemSettings')}
                    </button>
                  )}
                  <button
                    onClick={() => { setMenuOpen(false); setWelcomeOpen(true) }}
                    className="w-full text-start px-4 py-2 text-sm text-gray-700 dark:text-gray-300 hover:bg-gray-100 dark:hover:bg-gray-700 flex items-center gap-2"
                  >
                    <HelpCircle className="h-4 w-4 text-gray-400 dark:text-gray-500" />
                    {t('nav.help')}
                  </button>
                  <div className="border-t border-gray-100 dark:border-gray-700" />
                  <button
                    onClick={handleLogout}
                    className="w-full text-start px-4 py-2 text-sm text-gray-700 dark:text-gray-300 hover:bg-gray-100 dark:hover:bg-gray-700 flex items-center gap-2"
                  >
                    <LogOut className="h-4 w-4 text-gray-400 dark:text-gray-500" />
                    {t('nav.signOut')}
                  </button>
                </div>
              )}
            </div>
          </div>
        </div>
      </nav>
      <AppSidebar mobileOnly />
      {/* The footer ends the page's own column, so the dock beside it can fill the screen below the
          nav without pushing it off. */}
      <div className="flex flex-1 min-w-0">
        <div className="flex flex-1 min-w-0 flex-col">
          <main className="flex-1 min-w-0">
            <Outlet />
          </main>
          <PoweredByFooter />
        </div>
        {dockFrame.rendered && <Dock />}
      </div>
      <CommandPalette open={searchOpen} onClose={() => setSearchOpen(false)} projectKey={activeProjectKey} />
      <KeyboardShortcutsModal open={shortcutsOpen} onClose={() => setShortcutsOpen(false)} />
      <WelcomeModal
        open={welcomeOpen}
        onClose={() => setWelcomeOpen(false)}
        onDismiss={() => savePref({ key: 'welcome_dismissed', value: true })}
        alreadyDismissed={welcomeDismissed === true}
      />
    </div>
  )
}
