import { useAuth } from '@/contexts/AuthContext'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { isCustomerOnly } from '@/utils/sidebarNav'
import { NamespaceScopeDropdown } from '@/components/NamespaceScopeDropdown'
import { ProjectScopeDropdown } from '@/components/ProjectScopeDropdown'

/**
 * The Namespace and Project dropdowns at the top of the sidebar. A customer-only
 * user has no Namespace dropdown, and a Project list of portal projects only.
 */
export function ScopeSwitcher({ showLabels }: { showLabels: boolean }) {
  const { user } = useAuth()
  const { showSwitcher } = useNamespaceContext()
  const customerOnly = isCustomerOnly(user)

  return (
    <>
      {showSwitcher && !customerOnly && <NamespaceScopeDropdown showLabels={showLabels} />}
      <ProjectScopeDropdown showLabels={showLabels} customerOnly={customerOnly} />
      <div className="border-t border-gray-200 dark:border-gray-700 my-2" />
    </>
  )
}
