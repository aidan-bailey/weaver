import { useEffect } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import type { MyAgentSession } from '@/api/agentSessions'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { MY_AGENTS_KEY, NEEDS_YOU_KEY, useAgentSession } from '@/hooks/useAgentSession'
import { dockItemOfRow, paneNamespace, rowOutOfDate, sameDockItem, type DockItem } from '@/utils/agentDock'

/** Refetches the agent lists when the shown item's own view disagrees with its row in them. */
export function useRefreshStaleAgentRows(item: DockItem | null, rows: MyAgentSession[] | undefined): void {
  const qc = useQueryClient()
  const { activeNamespace } = useNamespaceContext()

  // The shown agent's own view is polled faster than the strip, so when it disagrees with the strip's
  // row the lists are stale: refetch them. This is the pane's cache entry, so it costs no request.
  const { data: view } = useAgentSession(item?.projectKey ?? '', item?.itemNumber ?? 0, {
    enabled: !!item,
    tabOpen: true,
    namespace: item ? paneNamespace(item.namespace, activeNamespace?.slug) : undefined,
  })
  const row = rows?.find((r) => sameDockItem(dockItemOfRow(r), item))
  const stale = rowOutOfDate(row, view)
  useEffect(() => {
    if (!stale) return
    void qc.invalidateQueries({ queryKey: MY_AGENTS_KEY })
    void qc.invalidateQueries({ queryKey: NEEDS_YOU_KEY })
  }, [stale, qc])
}
