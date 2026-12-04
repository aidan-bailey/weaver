import { Outlet } from 'react-router-dom'
import { AppSidebar } from '@/components/AppSidebar'
import { useSidebar } from '@/contexts/SidebarContext'
import { useLayout } from '@/contexts/LayoutContext'

/**
 * Layout route for every /:namespace page: the page container with the desktop
 * sidebar beside the routed page. It is the frame for all of them, drawn once,
 * so a scope switch (namespace or project) keeps the sidebar mounted rather
 * than redrawing it (ADEVT-138). AppShell renders only the mobile sidebar, so
 * a page routed outside this (or without its own AppSidebar) has none.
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
