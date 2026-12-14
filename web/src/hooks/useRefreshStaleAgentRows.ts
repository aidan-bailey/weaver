import { useEffect } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import type { AgentSessionView, MyAgentSession } from '@/api/agentSessions'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useAgentLiveStream } from '@/hooks/useAgentLive'
import { MY_AGENTS_KEY, NEEDS_YOU_KEY, useAgentSession } from '@/hooks/useAgentSession'
import { dockItemOfRow, paneNamespace, rowOutOfDate, sameDockItem, type DockItem } from '@/utils/agentDock'

/**
 * Reads the shown item's live session view, and refetches the agent lists when it disagrees with the
 * item's row in them. Returns the view (undefined while loading, or with no item).
 */
export function useRefreshStaleAgentRows(item: DockItem | null, rows: MyAgentSession[] | undefined): AgentSessionView | null | undefined {
  const qc = useQueryClient()
  const { activeNamespace } = useNamespaceContext()

  // The shown item's live stream, the one its pane holds too. Its signals refetch the view below.
  const ns = item ? paneNamespace(item.namespace, activeNamespace?.slug) : undefined
  useAgentLiveStream(item ? { projectKey: item.projectKey, itemNumber: item.itemNumber, namespace: ns } : null)

  // The shown agent's own view is polled faster than the strip, so when it disagrees with the strip's
  // row the lists are stale: refetch them. This is the pane's cache entry, so it costs no request.
  const { data: view } = useAgentSession(item?.projectKey ?? '', item?.itemNumber ?? 0, {
    enabled: !!item,
    tabOpen: true,
    namespace: ns,
  })
  const row = rows?.find((r) => sameDockItem(dockItemOfRow(r), item))
  const stale = rowOutOfDate(row, view)
  useEffect(() => {
    if (!stale) return
    void qc.invalidateQueries({ queryKey: MY_AGENTS_KEY })
    void qc.invalidateQueries({ queryKey: NEEDS_YOU_KEY })
  }, [stale, qc])
  return item ? view : undefined
}
