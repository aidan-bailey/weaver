import { NavLink, Outlet, useLocation } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Settings, Users, Route as RouteIcon, Plug, Lock, ToggleRight, Key, FolderGit2, Sparkles, ScrollText } from 'lucide-react'
import { useSidebar } from '@/contexts/SidebarContext'
import { useLayout } from '@/contexts/LayoutContext'
import { useNavigationGuard } from '@/contexts/NavigationGuardContext'
import { SystemSettingsSidebar } from '@/components/SystemSettingsSidebar'
import { ScrollableRow } from '@/components/ui/ScrollableRow'

export function SystemSettingsPage() {
  const { t } = useTranslation()
  const { collapsed } = useSidebar('settings')
  const { containerClass } = useLayout()
  const { guardRef, guardedNavigate } = useNavigationGuard()
  const { pathname } = useLocation()

  const navItems = [
    { to: 'general', label: t('admin.sidebar.general'), icon: Settings },
    { to: 'directory', label: t('admin.sidebar.directory'), icon: Users },
    { to: 'workflows', label: t('admin.sidebar.workflows'), icon: RouteIcon },
    { to: 'integrations', label: t('admin.sidebar.integrations'), icon: Plug },
    { to: 'repositories', label: t('admin.sidebar.repositories'), icon: FolderGit2 },
    { to: 'authentication', label: t('admin.sidebar.authentication'), icon: Lock },
    { to: 'api-keys', label: t('admin.sidebar.apiKeys'), icon: Key },
    { to: 'features', label: t('admin.sidebar.features'), icon: ToggleRight },
    { to: 'assistant-skills', label: t('admin.sidebar.assistantSkills'), icon: Sparkles },
    { to: 'logs', label: t('admin.sidebar.logs'), icon: ScrollText },
  ]

  return (
    <div className={`${containerClass(true)} py-6`}>
      {/* Phone: the sections as a strip of icons. It holds more than a screen's width, so it shows an
          arrow at an end that has more and keeps the current section in view. */}
      <nav className="sm:hidden mb-4">
        <ScrollableRow contentClassName="!gap-0" gradientFrom="from-gray-50 dark:from-gray-900" revealCurrentOn={pathname}>
        {navItems.map((item) => (
          <NavLink
            key={item.to}
            to={`/admin/${item.to}`}
            onClick={(e) => {
              if (guardRef.current?.()) {
                e.preventDefault()
                guardedNavigate(`/admin/${item.to}`)
              }
            }}
            className={({ isActive }) =>
              `flex shrink-0 flex-col items-center gap-1 py-3 px-4 text-xs font-medium transition-colors ${
                isActive
                  ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300'
                  : 'text-gray-500 hover:bg-gray-50 dark:text-gray-400 dark:hover:bg-gray-800'
              }`
            }
          >
            <item.icon className="h-5 w-5" />
            <span className="whitespace-nowrap">{item.label}</span>
          </NavLink>
        ))}
        </ScrollableRow>
      </nav>

      <div className={`flex transition-all duration-200 ${collapsed ? 'gap-4' : 'gap-8'}`}>
        <SystemSettingsSidebar />
        <div className="flex-1 min-w-0">
          <Outlet />
        </div>
      </div>
    </div>
  )
}
