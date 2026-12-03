import { useCallback, useMemo } from 'react'
import { useParams, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { fromUrlSegment } from '@/utils/namespaceUrl'
import { scopeForNamespace } from '@/utils/globalView'
import { namespaceSectionLabel } from '@/utils/sidebarNav'
import type { GlobalScope } from '@/api/global'

/**
 * Where a global page looks, from its route: `/d/...` spans every namespace the
 * caller can see, narrowed by the `namespace` filter in the query string;
 * `/<slug>/...` is that one namespace and ignores the filter.
 */
export function useGlobalScope() {
  const { t } = useTranslation()
  const { namespace: routeSegment = 'd' } = useParams<{ namespace: string }>()
  const { namespaces } = useNamespaceContext()
  const [searchParams, setSearchParams] = useSearchParams()

  const activeSlug = fromUrlSegment(routeSegment)
  const isGlobal = activeSlug === 'default'

  const raw = searchParams.get('namespace') ?? ''
  const selected = useMemo(() => raw.split(',').filter(Boolean), [raw])

  const setSelected = useCallback(
    (slugs: string[]) =>
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev)
          if (slugs.length) next.set('namespace', slugs.join(','))
          else next.delete('namespace')
          return next
        },
        { replace: true },
      ),
    [setSearchParams],
  )

  const scope: GlobalScope = useMemo(
    () => (isGlobal ? (selected.length ? { namespace: selected } : {}) : scopeForNamespace(activeSlug)),
    [isGlobal, selected, activeSlug],
  )

  const scopeLabel = namespaceSectionLabel(
    t,
    routeSegment,
    namespaces.find((ns) => ns.slug === activeSlug)?.display_name,
  )

  return { isGlobal, activeSlug, scope, scopeLabel, selected, setSelected, namespaces }
}
