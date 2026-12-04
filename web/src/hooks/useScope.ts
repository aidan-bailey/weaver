import { useCallback, useMemo } from 'react'
import { useLocation } from 'react-router-dom'
import { useNavigationGuard } from '@/contexts/NavigationGuardContext'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useRememberedScope, rememberScope } from '@/hooks/useRememberedScope'
import { setLastProjectKey } from '@/hooks/useLastProjectKey'
import { SCOPE_SWITCH_STATE, carryParams, pageFromPath, sameScope, scopeFromPath, scopeTarget } from '@/utils/scope'
import type { Scope } from '@/utils/scope'

/**
 * The current scope, (namespace or Global) × (project or All), and a way to
 * change it.
 *
 * The URL is the source of truth: on a scoped route the scope is the URL's
 * (`fromUrl`); on a page whose URL carries none (`/user`, `/preferences`,
 * `/admin`) it is the remembered one.
 *
 * `setScope` on a scoped route navigates client-side, through the
 * unsaved-changes guard, to the same page in the new scope, or to Items where
 * that page doesn't exist; the route change refetches the data (see
 * `NamespaceGuard`). The query string's params that still mean something in the
 * new scope carry over (see `carryParams`), and the navigation carries
 * `SCOPE_SWITCH_STATE` so the destination can tell a scope switch from any
 * other navigation. On an unscoped page it stays put and writes what
 * `NamespaceGuard` would write after navigating to the same scope: the
 * remembered scope, the last project key when `next` names a project (a
 * project-less `next` leaves the stored key alone), and the active namespace.
 */
export function useScope(): { scope: Scope; fromUrl: boolean; setScope: (next: Scope) => void } {
  const { pathname, search } = useLocation()
  const { guardedNavigate } = useNavigationGuard()
  const { syncFromUrl } = useNamespaceContext()
  const remembered = useRememberedScope()

  const parsed = scopeFromPath(pathname)
  const urlNamespace = parsed?.namespace
  const urlProjectKey = parsed?.projectKey ?? null
  // Rebuilt from primitives so the object stays the same while the scope does.
  const urlScope = useMemo<Scope | null>(
    () => (urlNamespace === undefined ? null : { namespace: urlNamespace, projectKey: urlProjectKey }),
    [urlNamespace, urlProjectKey],
  )
  const scope = urlScope ?? remembered

  const setScope = useCallback(
    (next: Scope) => {
      if (sameScope(next, scope)) return
      if (urlScope) {
        const page = pageFromPath(pathname)
        const qs = carryParams(scope, next, page, search)
        guardedNavigate(scopeTarget(next, page) + (qs ? '?' + qs : ''), { state: SCOPE_SWITCH_STATE })
        return
      }
      // The same writes NamespaceGuard makes on a scoped page: a project is
      // remembered for the palette, `g o` and the top bar; All leaves it be.
      rememberScope(next)
      if (next.projectKey !== null) setLastProjectKey(next.projectKey)
      syncFromUrl(next.namespace)
    },
    [scope, urlScope, pathname, search, guardedNavigate, syncFromUrl],
  )

  return { scope, fromUrl: urlScope !== null, setScope }
}
