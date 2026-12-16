import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { useAuth } from '@/contexts/AuthContext'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { useScope } from '@/hooks/useScope'
import { useLoomSettings } from '@/hooks/useAgentSession'
import { useDockHalves } from '@/hooks/useDock'
import { toUrlSegment } from '@/utils/namespaceUrl'
import { buildNavigationCatalog } from '@/utils/navigationCatalog'
import type { NavigationEntry } from '@/utils/navigationCatalog'

/**
 * The command palette's navigation catalog for the current user: gated,
 * translated and aware of the current scope.
 *
 * All the logic lives in `buildNavigationCatalog` (`@/utils/navigationCatalog`),
 * which is pure and unit-tested; this hook only gathers its inputs from
 * context. The scope is the one `AppSidebar` lists pages for (`useScope`).
 */
export function useNavigationCatalog(): NavigationEntry[] {
  const { t } = useTranslation()
  const { p } = useNamespacePath()
  const { user } = useAuth()
  const { namespaces } = useNamespaceContext()
  const { scope } = useScope()
  const { enabled: agentsEnabled } = useLoomSettings()
  const { assistant } = useDockHalves()

  return useMemo(
    () =>
      buildNavigationCatalog({
        t,
        p,
        toSegment: toUrlSegment,
        user,
        scope,
        namespaces,
        agentsEnabled,
        assistant,
      }),
    [t, p, user, scope, namespaces, agentsEnabled, assistant],
  )
}
