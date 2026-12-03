import { Outlet } from 'react-router-dom'
import { AppSidebar } from '@/components/AppSidebar'
import { useSidebar } from '@/contexts/SidebarContext'
import { useLayout } from '@/contexts/LayoutContext'

/**
 * Layout route for pages that own no layout of their own: the page container
 * with the desktop sidebar beside the routed page, the same frame the project
 * list and the user pages draw themselves. AppShell renders only the mobile
 * sidebar, so a page routed without this (or its own AppSidebar) has none.
 */
export function SidebarLayout() {
  const { collapsed } = useSidebar('app')
  const { containerClass } = useLayout()

  return (
    <div className={`${containerClass(true)} py-6`}>
      <div className={`flex transition-all duration-200 ${collapsed ? 'gap-4' : 'gap-8'}`}>
        <AppSidebar />
        <div className="flex-1 min-w-0">
          <Outlet />
        </div>
      </div>
    </div>
  )
}
