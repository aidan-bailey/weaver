import type { NavigationEntry } from '@/utils/navigationCatalog'

export interface PageTitleInput {
  pathname: string
  /** The palette's catalog (`useNavigationCatalog`): where the user can go, with translated labels. */
  entries: readonly NavigationEntry[]
  /** What the page belongs to: its project's key, or the settings area it is a section of. */
  section?: string
  brandName: string
}

/** A work item's page, which names itself once its item has loaded. */
const ITEM_PAGE = /^\/[^/]+\/projects\/[^/]+\/items\/\d+\/?$/

/**
 * The browser tab's title for a page, "Pull requests · WEB - Weaver", or null for a page that sets
 * its own. The label is that of the page's navigation entry; a detail page takes its list's.
 */
export function pageTitle({ pathname, entries, section, brandName }: PageTitleInput): string | null {
  if (ITEM_PAGE.test(pathname)) return null
  const routes = entries.flatMap(({ target, label }) => (target.kind === 'route' ? [{ path: target.to, label }] : []))
  // The projects list and a project's overview sit above other pages in the URL, so each names only itself.
  const isParent = (path: string) => routes.some((other) => other.path.startsWith(`${path}/`))
  const nearest = routes
    .filter(({ path }) => pathname === path || (pathname.startsWith(`${path}/`) && !isParent(path)))
    .sort((a, b) => b.path.length - a.path.length)
    .at(0)
  const page = [nearest?.label, section].filter(Boolean).join(' · ')
  return page ? `${page} - ${brandName}` : brandName
}
