import { useEffect } from 'react'
import { useLocation } from 'react-router-dom'
import { useBrand } from '@/contexts/BrandContext'
import { useNavigationCatalog } from '@/hooks/useNavigationCatalog'
import { pageTitle } from '@/utils/pageTitle'

/**
 * Names the browser tab after the page (see `pageTitle`). A work item's page sets its own title: this
 * leaves it alone there, since a parent's effect runs after its child's and would overwrite it.
 */
export function usePageTitle(section?: string) {
  const { pathname } = useLocation()
  const { brandName } = useBrand()
  const entries = useNavigationCatalog()
  const title = pageTitle({ pathname, entries, section, brandName })

  useEffect(() => {
    if (title !== null) document.title = title
  }, [title])

  // The pages outside the app shell (sign-in) set no title, so the last page's must not stay on them.
  useEffect(() => () => { document.title = brandName }, [brandName])
}
