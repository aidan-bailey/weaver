import { NavLink, Routes, Route, Navigate, useLocation } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Palette, Lock, Bell, User, Settings, Sparkles } from 'lucide-react'
import { useSidebar } from '@/contexts/SidebarContext'
import { useLayout } from '@/contexts/LayoutContext'
import { useAuth } from '@/contexts/AuthContext'
import { isSystemAdmin } from '@/utils/sidebarNav'
import { PreferencesSidebar } from '@/components/PreferencesSidebar'
import { ScrollableRow } from '@/components/ui/ScrollableRow'
import { ProfilePage } from './ProfilePage'
import { GeneralPage } from './GeneralPage'
import { AppearancePage } from './AppearancePage'
import { NotificationsPage } from './NotificationsPage'
import { AuthenticationPage } from './AuthenticationPage'
import { AssistantSkillsPreferencesPage } from './AssistantSkillsPreferencesPage'

export function PreferencesPage() {
  const { t } = useTranslation()
  const { collapsed } = useSidebar('settings')
  const { containerClass } = useLayout()
  const { user } = useAuth()
  const showAssistantSkills = isSystemAdmin(user)
  const { pathname } = useLocation()

  const navItems = [
    { to: 'profile', label: t('preferences.sidebar.profile'), icon: User },
    { to: 'general', label: t('preferences.sidebar.general'), icon: Settings },
    { to: 'appearance', label: t('preferences.sidebar.appearance'), icon: Palette },
    { to: 'notifications', label: t('preferences.sidebar.notifications'), icon: Bell },
    { to: 'authentication', label: t('preferences.sidebar.authentication'), icon: Lock },
    ...(showAssistantSkills ? [{ to: 'assistant-skills', label: t('preferences.sidebar.assistantSkills'), icon: Sparkles }] : []),
  ]

  return (
    <div className={`${containerClass(true)} py-6 overflow-x-clip`}>
      {/* Phone: the sections as a strip of icons, with an arrow at an end that has more and the current
          section kept in view. */}
      <nav className="sm:hidden mb-4">
        <ScrollableRow contentClassName="!gap-0" gradientFrom="from-gray-50 dark:from-gray-900" revealCurrentOn={pathname}>
        {navItems.map((item) => (
          <NavLink
            key={item.to}
            to={`/preferences/${item.to}`}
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
        <PreferencesSidebar />
        <div className="flex-1 min-w-0">
          <div className="max-w-3xl mx-auto">
            <Routes>
              <Route index element={<Navigate to="profile" replace />} />
              <Route path="profile" element={<ProfilePage />} />
              <Route path="general" element={<GeneralPage />} />
              <Route path="appearance" element={<AppearancePage />} />
              <Route path="notifications" element={<NotificationsPage />} />
              <Route path="authentication" element={<AuthenticationPage />} />
              <Route
                path="assistant-skills"
                element={showAssistantSkills ? <AssistantSkillsPreferencesPage /> : <Navigate to="/preferences/profile" replace />}
              />
              <Route path="api-keys" element={<Navigate to="/preferences/authentication" replace />} />
            </Routes>
          </div>
        </div>
      </div>
    </div>
  )
}
