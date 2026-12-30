import { useEffect, useMemo, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ArrowLeft } from 'lucide-react'
import { AgentItemHeader } from '@/components/agent/AgentItemHeader'
import { AgentRail } from '@/components/agent/AgentRail'
import { AgentSessionPane } from '@/components/agent/AgentSessionPane'
import { AgentSidePanel } from '@/components/agent/AgentSidePanel'
import { Spinner } from '@/components/ui/Spinner'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useDockHalves } from '@/hooks/useDock'
import { useAgentChats } from '@/hooks/useAssistant'
import { useAgentLand } from '@/hooks/useAgentLand'
import { useAgentPush } from '@/hooks/useAgentPush'
import { useAgentSession, useMyAgentSessions } from '@/hooks/useAgentSession'
import { LG_MEDIA_QUERY, XL_MEDIA_QUERY, useMediaQuery } from '@/hooks/useMediaQuery'
import { useRefreshStaleAgentRows } from '@/hooks/useRefreshStaleAgentRows'
import { usePublicSettings } from '@/hooks/useSystemSettings'
import { useWorkspacePanel } from '@/hooks/useWorkspacePanel'
import { documentsOfKind } from '@/utils/agentDocuments'
import { dockItemOfRow, paneNamespace, resolveDockItem, sameDockItem, type DockItem } from '@/utils/agentDock'
import { isLive } from '@/utils/agentSession'
import { jobsButton } from '@/utils/agentPanel'
import { dockItemOf } from '@/utils/dock'
import { AGENT_WORKSPACE_PATH, keptWorkspaceItem, workspaceItemFromPath, workspaceMiddle, type SelectedSession } from '@/utils/agentWorkspace'

/**
 * The Agents workspace: the user's agents in a rail, and the selected agent's item header and chat beside it.
 * The URL selects the agent. With none selected, the page keeps the agent it first showed without a selection (the
 * first row's at the time), else none; below lg nothing shows beside the rail until an agent is picked.
 * A live agent's side panel (its Mockup, Design, Plan, Changes and Jobs tabs, `AgentSidePanel`) shows as a third
 * column from xl, widened over the conversation, or behind buttons in the item header. The rules for which are in
 * `utils/agentPanel`.
 * The rail also lists the user's agent chats (Designer, Planner, ...). An item with chats and no loom session shows its
 * header with the description open where the loom pane would be; the chat itself opens in the dock. An item that is not
 * the user's (another user's agent, which a table row links to) shows the loom pane when its own session is live.
 */
export function AgentWorkspacePage() {
  const { t } = useTranslation()
  const { pathname } = useLocation()
  const { activeNamespace } = useNamespaceContext()
  const { agents: loom, assistant } = useDockHalves()
  const available = loom || assistant
  const { isPending: settingsPending } = usePublicSettings()
  const { data: rows, error } = useMyAgentSessions(loom)
  const { data: chats, error: chatsError } = useAgentChats(assistant)
  // undefined only while the assistant's list loads: the rail waits on it and the middle column holds the item header.
  const chatList = assistant ? (chats ?? (chatsError ? [] : undefined)) : []
  const selection = useMemo(() => workspaceItemFromPath(pathname), [pathname])
  const [kept, setKept] = useState<DockItem | null>(null)
  const nextKept = keptWorkspaceItem(selection, kept, rows)
  useEffect(() => {
    if (nextKept && !kept) setKept(nextKept)
  }, [nextKept, kept])
  const shown = resolveDockItem(selection, nextKept, rows)
  const isLg = useMediaQuery(LG_MEDIA_QUERY)
  // The chat column shows the selected agent, or while the list loads with nothing selected, a spinner. Below lg it
  // takes the rail's place, so with nothing selected it isn't rendered at all: no hidden chat polls its session.
  const chatColumn = !!selection || (isLg && (!!shown || (loom && rows === undefined && !error)))
  // 'item' when the shown item has agent chats but no loom session: its header stands where the loom pane would.
  // A selection with no row of the user's own and a chat on it may be another user's agent: ask for that item's own
  // session (the rows list only the user's), so a live one shows in the loom pane. Disabled for every other case.
  const sessionAsked = !!shown && loom && !!rows && !!chatList && !rows.some((r) => sameDockItem(dockItemOfRow(r), shown)) &&
    chatList.some((c) => c.item && sameDockItem(dockItemOf(c.item), shown))
  const selectedSession = useAgentSession(shown?.projectKey ?? '', shown?.itemNumber ?? 0, {
    enabled: sessionAsked,
    tabOpen: true,
    namespace: shown ? paneNamespace(shown.namespace, activeNamespace?.slug) : undefined,
  })
  // 'unknown' while it loads or if it fails: the header stands in, as for an item with no session.
  const sessionKnown: SelectedSession =
    !sessionAsked || !selectedSession.isSuccess ? 'unknown' : isLive(selectedSession.data?.session) ? 'live' : 'none'
  const middle = shown ? workspaceMiddle(loom, shown, rows, chatList, sessionKnown) : 'loom'
  // The hook polls the shown agent's session, so it runs only while that chat shows: not while the page is off
  // (loom off, a customer-only user, settings still loading), nor below lg with nothing selected.
  // It returns that view, so the side panel below reads it from the same query as the pane: no second request.
  const view = useRefreshStaleAgentRows(loom && chatColumn && middle === 'loom' ? shown : null, rows)
  const isXl = useMediaQuery(XL_MEDIA_QUERY)
  const itemKey = shown ? `${shown.namespace}/${shown.projectKey}-${shown.itemNumber}` : null
  const panel = useWorkspacePanel(itemKey, view, isXl)
  const agentLand = useAgentLand()
  const agentPush = useAgentPush()
  const [descriptionOpen, setDescriptionOpen] = useState(false)
  // The chat-only header shows its description open for each item: the item a user collapsed it on is the one remembered.
  const [collapsedItemKey, setCollapsedItemKey] = useState<string | null>(null)
  // Picking another item forgets the collapse, so coming back to the first one finds its description open again.
  const [lastItemKey, setLastItemKey] = useState(itemKey)
  if (lastItemKey !== itemKey) {
    setLastItemKey(itemKey)
    setCollapsedItemKey(null)
  }
  const itemDescriptionOpen = collapsedItemKey !== itemKey

  // The shown item's title as its loom session row has it.
  const rowItemTitle = shown ? rows?.find((r) => sameDockItem(dockItemOfRow(r), shown))?.item_title : undefined

  const heading = <h1 className="sr-only">{t('agentWorkspace.title')}</h1>

  if (settingsPending) {
    return (
      <>
        {heading}
        <div className="flex justify-center py-12">
          <Spinner />
        </div>
      </>
    )
  }

  if (!available) {
    return (
      <>
        {heading}
        <div className="border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-6 text-center">
          <p className="text-sm text-gray-500 dark:text-gray-400">{t('agents.loomOff')}</p>
        </div>
      </>
    )
  }

  const railClass = selection
    ? 'hidden lg:flex lg:w-72 lg:shrink-0'
    : chatColumn
      ? 'flex w-full lg:w-72 lg:shrink-0'
      : 'flex w-full'

  return (
    <>
      {heading}
      <div className="flex h-(--app-fill-h) min-h-0 gap-4">
        <AgentRail
          rows={loom ? rows : []}
          chats={chatList}
          loom={loom}
          error={error}
          current={chatColumn ? shown : null}
          className={`${railClass}${chatColumn ? ' lg:border-r' : ''}`}
        />
        {chatColumn && (
          <div className="flex min-w-0 flex-1 flex-col">
            {shown ? (
              <>
                <Link
                  to={AGENT_WORKSPACE_PATH}
                  className="mb-1 flex items-center gap-1 py-1 text-sm text-indigo-600 hover:underline lg:hidden dark:text-indigo-400"
                >
                  <ArrowLeft className="h-4 w-4" aria-hidden />
                  {t('agentWorkspace.backToList')}
                </Link>
                <AgentItemHeader
                  item={shown}
                  rowTitle={
                    middle === 'item'
                      ? chats?.find((c) => c.item && sameDockItem(dockItemOf(c.item), shown))?.item?.title
                      : rowItemTitle
                  }
                  descriptionOpen={middle === 'item' ? itemDescriptionOpen : descriptionOpen}
                  onToggleDescription={() =>
                    middle === 'item' ? setCollapsedItemKey(itemDescriptionOpen ? itemKey : null) : setDescriptionOpen((o) => !o)
                  }
                  panelButtons={
                    middle === 'loom' && panel.form === 'buttons'
                      ? {
                          mockup: panel.facts.mockup,
                          design: documentsOfKind(panel.facts.documents, 'design').length > 0,
                          plan: documentsOfKind(panel.facts.documents, 'plan').length > 0,
                          added: panel.facts.added,
                          removed: panel.facts.removed,
                          jobs: panel.facts.liveJobs,
                          showJobs: jobsButton(panel.facts),
                          onOpen: panel.openFrom,
                        }
                      : undefined
                  }
                />
                {middle === 'loom' && (
                  <div className="flex min-h-0 flex-1 flex-col">
                    <AgentSessionPane
                      key={`${shown.namespace}/${shown.projectKey}-${shown.itemNumber}`}
                      namespace={shown.namespace}
                      projectKey={shown.projectKey}
                      itemNumber={shown.itemNumber}
                      cover={
                        panel.form === 'widened' && panel.tab && itemKey ? (
                          <AgentSidePanel
                            key={itemKey}
                            item={shown}
                            facts={panel.facts}
                            tabs={panel.tabs}
                            tab={panel.tab}
                            onSelectTab={panel.selectTab}
                            widened
                            onToggleWidened={panel.showChat}
                            changesOpen={panel.changesOpen}
                            onChangesOpenChange={panel.setChangesOpen}
                            jobPick={panel.jobPick}
                            lastJob={panel.lastJob}
                            onJobPick={panel.setJobPick}
                            onJobShown={panel.setLastJob}
                            land={agentLand.stateOf(itemKey)}
                            onLand={(head) => agentLand.land(shown, itemKey, head)}
                            push={agentPush.stateOf(itemKey)}
                            onPush={() => agentPush.push(shown, itemKey)}
                            itemTitle={rowItemTitle ?? ''}
                            className="flex min-h-48 flex-1 flex-col"
                          />
                        ) : undefined
                      }
                    />
                  </div>
                )}
              </>
            ) : (
              <div className="flex flex-1 items-center justify-center">
                <Spinner />
              </div>
            )}
          </div>
        )}
        {chatColumn && shown && itemKey && middle === 'loom' && panel.form === 'beside' && panel.tab && (
          <AgentSidePanel
            key={itemKey}
            item={shown}
            facts={panel.facts}
            tabs={panel.tabs}
            tab={panel.tab}
            onSelectTab={panel.selectTab}
            widened={false}
            onToggleWidened={panel.widen}
            onHide={panel.hide}
            changesOpen={panel.changesOpen}
            onChangesOpenChange={panel.setChangesOpen}
            jobPick={panel.jobPick}
            lastJob={panel.lastJob}
            onJobPick={panel.setJobPick}
            onJobShown={panel.setLastJob}
            land={agentLand.stateOf(itemKey)}
            onLand={(head) => agentLand.land(shown, itemKey, head)}
            push={agentPush.stateOf(itemKey)}
            onPush={() => agentPush.push(shown, itemKey)}
            itemTitle={rowItemTitle ?? ''}
            className="flex min-w-0 flex-1 flex-col border-l pl-4 border-gray-200 dark:border-gray-700"
          />
        )}
      </div>
    </>
  )
}
