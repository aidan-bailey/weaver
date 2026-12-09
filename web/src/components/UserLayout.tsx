import type { ReactNode } from 'react'
import { AppSidebar } from '@/components/AppSidebar'
import { useLayout } from '@/contexts/LayoutContext'
import { useSidebar } from '@/contexts/SidebarContext'

/** The frame of the `/user/*` pages: the app sidebar beside a content column. */
export function UserLayout({ children }: { children: ReactNode }) {
  const { collapsed } = useSidebar('app')
  const { containerClass } = useLayout()

  return (
    <div className={`${containerClass(true)} py-6 h-full flex flex-col`}>
      <div className={`flex flex-1 min-h-0 transition-all duration-200 ${collapsed ? 'gap-4' : 'gap-8'}`}>
        <AppSidebar />
        <div className="flex-1 min-w-0">{children}</div>
      </div>
    </div>
  )
}
