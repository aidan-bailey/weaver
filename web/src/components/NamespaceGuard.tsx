import { useEffect } from 'react'
import { Outlet, useLocation, useParams } from 'react-router-dom'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { fromUrlSegment } from '@/hooks/useNamespacePath'
import { rememberScope } from '@/hooks/useRememberedScope'
import { setLastProjectKey } from '@/hooks/useLastProjectKey'
import { setNamespaceSlug } from '@/api/client'
import { scopeFromPath } from '@/utils/scope'

/**
 * Route-level component that syncs the :namespace URL param to NamespaceContext.
 * Sets the API client namespace synchronously so child components make requests
 * against the correct namespace even on first render. Also remembers the URL's
 * scope (namespace and project), which `/` and unscoped pages fall back to.
 */
export function NamespaceGuard() {
  const { namespace } = useParams<{ namespace: string }>()
  const { pathname } = useLocation()
  const { syncFromUrl } = useNamespaceContext()

  const slug = fromUrlSegment(namespace ?? 'd')

  // Synchronously update the API client before children render.
  // This ensures API calls in child components use the correct namespace
  // even when navigating cross-namespace (e.g. from global inbox).
  setNamespaceSlug(slug === 'default' ? null : slug)

  // Async sync for React state (context, localStorage)
  useEffect(() => {
    syncFromUrl(slug)
  }, [slug, syncFromUrl])

  const urlScope = scopeFromPath(pathname)
  const scopeNamespace = urlScope?.namespace
  const scopeProjectKey = urlScope?.projectKey ?? null
  useEffect(() => {
    if (scopeNamespace === undefined) return
    rememberScope({ namespace: scopeNamespace, projectKey: scopeProjectKey })
    // The stored key still feeds the command palette's entity search, the New
    // Item dialog, the `g o` shortcut and AppShell's clear-on-404/403 effect.
    // The sidebar list follows useScope(), not this key.
    if (scopeProjectKey !== null) setLastProjectKey(scopeProjectKey)
  }, [scopeNamespace, scopeProjectKey])

  return <Outlet />
}
