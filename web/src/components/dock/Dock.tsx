import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { useLocation } from 'react-router-dom'
import { Bot } from 'lucide-react'
import { AgentSessionPane } from '@/components/agent/AgentSessionPane'
import { CloseAgentModal } from '@/components/agent/CloseAgentModal'
import { CloseFinishedModal } from '@/components/agent/CloseFinished'
import { AssistantChatPane } from '@/components/assistant/AssistantChatPane'
import { AssistantResizeHandle } from '@/components/assistant/AssistantResizeHandle'
import { DOCK_ASIDE_CLASS, dockWidthStyle } from '@/components/ui/dockFrame'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useNavigationGuard } from '@/contexts/NavigationGuardContext'
import { useScreens } from '@/contexts/ScreensContext'
import { useAssistantScreens } from '@/hooks/useAssistantScreens'
import { useDockActions, useDockFrame, useDockHalves, useDockLists } from '@/hooks/useDock'
import { useDockWidth } from '@/hooks/useDockWidth'
import { LG_MEDIA_QUERY, SM_MEDIA_QUERY, useMediaQuery } from '@/hooks/useMediaQuery'
import { usePageScrollLock } from '@/hooks/usePageScrollLock'
import { useRefreshStaleAgentRows } from '@/hooks/useRefreshStaleAgentRows'
import { useWorkItem } from '@/hooks/useWorkItems'
import { paneNamespace } from '@/utils/agentDock'
import { finishedAgents, isCloseFailed } from '@/utils/agentSession'
import { agentIcon, agentLabel } from '@/utils/agentIcons'
import { chatWord, sessionWord } from '@/utils/agentStatus'
import { isWorkspacePath, workspacePath } from '@/utils/agentWorkspace'
import { getLocalizedError } from '@/utils/apiError'
import type { MyAgentSession } from '@/api/agentSessions'
import type { AssistantScreen } from '@/api/assistantTypes'
import { listModel, shownItem, type ListRow, type LiveTabState } from '@/utils/assistantList'
import { activeAgentRow, agentsAnswered, dockItemOf, dockLabelKeys, dockWho, DOCK_WIDTH_PREF, pinShown } from '@/utils/dock'
import { shownConversation } from '@/utils/assistantTabs'
import { busyAgentNames, closeBusyCopy } from '@/utils/dockClose'
import { dockTabs } from '@/utils/dockTabs'
import { itemPath } from '@/utils/globalView'
import { closePanel, onScreensRead, openNewest } from '@/utils/screenPanel'
import { CloseItemModal } from './CloseItemModal'
import { DockList } from './DockList'
import { DockPin } from './DockPin'
import { DockTabs } from './DockTabs'
import { ScreenPanel } from './ScreenPanel'
import { DockTopLine, type DockTopLineShown, type DockTopLineWho } from './DockTopLine'

const NO_SCREENS: AssistantScreen[] = []

/**
 * The dock's one open dialog, so two can never be open at once; opening one replaces any other. The dock owns it, not
 * the list or a row: a close's refetch re-renders the row (or removes it) and the list can be dismissed, and a
 * dialog must outlive both. A `row` is the row as it was when the user used its control.
 */
type DockDialog =
  | { kind: 'chats'; ids: string[]; busyAgents: string[] } // the busy-close confirm: these chats, and the agent of each that is busy
  | { kind: 'agent'; row: ListRow } // an agent's close, from a row with no chats
  | { kind: 'item'; row: ListRow } // an item's chats and its agent, from a row with both
  | { kind: 'finished'; agents: MyAgentSession[] } // the finished agents the list's Finished, to review heading offers to close
  | null

/**
 * The one right-hand dock (design: docs/superpowers/specs/2026-12-09-assistant-and-agents-dock-design.md):
 * a column at lg and up, an overlay below. Its top line names what it shows and opens the list of
 * chats and agents; under it, for an item, the tab row (a tab per chat, `+`, the loom agent's tab); then the assistant view (the
 * item's chat, or General) or the agent view (`AgentSessionPane`). Mount it only while it shows
 * (`useDockFrame().rendered`), so a closed dock polls nothing.
 */
export function Dock(): ReactElement {
  const { t } = useTranslation()
  const halves = useDockHalves()
  const { open, listOpen, savedWidth, assistantAgents, keep } = useDockFrame()
  const { display, tabs, tabState, unread, agents, agentsError, generalId, mismatch, pagePullRequest } = useDockLists()
  const { setOpen, chooseView, setListOpen, pickGeneral, pickRow, showPageItem, setKeep, chooseChat, closeChats, agentCloseSeen } = useDockActions()
  const { activeNamespace, namespaces } = useNamespaceContext()
  const { guardLinkClick } = useNavigationGuard()
  const onWorkspace = isWorkspacePath(useLocation().pathname)
  const labels = dockLabelKeys(halves)
  const { width, onResize, onCommit, onReset } = useDockWidth(DOCK_WIDTH_PREF, savedWidth)
  // Below sm the dock covers the whole page, which must not scroll behind it.
  usePageScrollLock(!useMediaQuery(SM_MEDIA_QUERY))
  const listId = useId()
  const topLineRef = useRef<HTMLButtonElement>(null)
  // A failed pick or close shows under the top line, whichever view is open.
  const [error, setError] = useState<string | null>(null)
  const [dialog, setDialog] = useState<DockDialog>(null)
  // What the open transcript knows about its chat being busy, sooner than the polled chat list.
  const [liveBusy, setLiveBusy] = useState<LiveTabState | null>(null)

  // The shown chat's screens (docs/superpowers/specs/2026-12-15-assistant-screens-design.md): read only while
  // the dock shows a chat whose agent can show them, so the Assistant makes no request.
  const { panel, setPanel, holdPickFor } = useScreens()
  const wide = useMediaQuery(LG_MEDIA_QUERY)
  const conv = shownConversation(tabState, generalId)
  const shownAgentKey = tabs.find((x) => x.id === conv)?.agent.key
  const agentHasScreens = assistantAgents?.find((a) => a.key === shownAgentKey)?.screens === true
  const { data: screensRead } = useAssistantScreens(conv, open && agentHasScreens && halves.assistant)
  const screenList = agentHasScreens && halves.assistant ? (screensRead ?? NO_SCREENS) : NO_SCREENS
  const panelState = panel(conv ?? '')
  // The first read of a chat only sets its mark; a later one with a newer screen opens the panel at it.
  useEffect(() => {
    if (conv && screensRead) setPanel(conv, (s) => onScreensRead(s, screensRead))
  }, [conv, screensRead, setPanel])
  // Closing the dock closes the panel of the chat it showed, so reopening it brings no panel back. (Switching
  // chats leaves each one's panel as it was.)
  const convRef = useRef(conv)
  convRef.current = conv
  useEffect(
    () => () => {
      if (convRef.current) setPanel(convRef.current, closePanel)
    },
    [setPanel],
  )
  // Stable while the chat is, so the panel's Esc listener is not re-bound on every render of the dock.
  const onPanelState = useCallback(
    (f: Parameters<typeof setPanel>[1]) => {
      if (conv) setPanel(conv, f)
    },
    [conv, setPanel],
  )
  const screenShown =
    !!conv && panelState.open && display.view === 'assistant' && screenList.some((s) => s.id === panelState.shown)
  const openScreen = () => {
    if (!conv) return
    if (display.view !== 'assistant') chooseView('assistant')
    setPanel(conv, (s) => openNewest(s, screenList))
  }
  const showChat = () => {
    if (conv) setPanel(conv, closePanel)
  }

  const shownRef = display.shown.kind === 'item' ? display.shown.item : null
  const agentRow = activeAgentRow(agents, shownRef)
  // Kept by value, so a new ref for the same item (each poll) neither re-keys the pane nor re-polls it.
  const [shownNs, shownProject, shownNumber] = shownRef ? [shownRef.namespace, shownRef.project_key, shownRef.number] : ['', '', 0]
  const agentItem = useMemo(
    () => (shownProject ? dockItemOf({ namespace: shownNs, project_key: shownProject, number: shownNumber }) : null),
    [shownNs, shownProject, shownNumber],
  )

  // The item's live session view, polled while the agent view shows it, and on the assistant view
  // while the item has an active agent, since the pin reads it. When it disagrees with its row, the
  // agents list is stale and refetches.
  const liveView = useRefreshStaleAgentRows(display.view === 'agent' || (display.loomTabShown && agentRow) ? agentItem : null, agents)
  // A session this dock asked to close that its view shows ended (or its close failed) is told to the provider,
  // which holds the ask and moves the dock on. Keyed on what is read, not the view's identity, so a poll that
  // changes nothing says nothing twice; a dock shown after the session ended says it on mount. An end waits for
  // the agents list to answer (data or an error): the provider picks the next agent from it, and a dock just
  // shown has not loaded it yet. A failure needs no list.
  const liveSession = liveView?.session
  const liveSessionId = liveSession?.id
  const liveEnded = !!liveSession?.ended_at
  const liveCloseFailed = isCloseFailed(liveSession)
  const listAnswered = agentsAnswered(agents, agentsError)
  useEffect(() => {
    if (display.view !== 'agent' || !agentItem || !liveSessionId) return
    if (liveEnded) {
      if (listAnswered) agentCloseSeen(agentItem, liveSessionId, 'ended')
    } else if (liveCloseFailed) agentCloseSeen(agentItem, liveSessionId, 'failed')
  }, [display.view, agentItem, liveSessionId, liveEnded, liveCloseFailed, listAnswered, agentCloseSeen])
  // The pin shows while the Inbox would list the item's agent, and only on the assistant view, so the
  // hidden pane never holds one: its reply box mounts afresh from the shared draft on each switch.
  const pin =
    agentRow && pinShown(display, agentRow, liveView) ? (
      <DockPin key={agentRow.id} row={agentRow} namespace={paneNamespace(agentRow.namespace_slug, activeNamespace?.slug)} />
    ) : null

  // The top line names what shows: an item by its chat or agent row, else (a draft made on an item
  // page, or an item whose agent ended) by the item itself, read through paneNamespace so the active
  // namespace's page shares its cached query.
  const named = useMemo(() => shownItem(tabState, tabs, agents), [tabState, tabs, agents])
  const titleItem = shownRef && named && named.title === null ? named.item : null
  const { data: titleWorkItem } = useWorkItem(
    titleItem?.project_key ?? '',
    titleItem?.number ?? 0,
    titleItem ? paneNamespace(titleItem.namespace, activeNamespace?.slug) : undefined,
  )
  const topLine: DockTopLineShown =
    shownRef && named
      ? {
          kind: 'item',
          displayId: named.displayId,
          title: named.title ?? titleWorkItem?.title ?? null,
          path: itemPath(shownRef.namespace, shownRef.project_key, shownRef.number),
          pullRequest: pagePullRequest,
        }
      : display.shown.kind === 'general'
        ? { kind: 'general' }
        : { kind: 'agents' }

  // Who the dock is with and what they are doing, from what the tabs read: the shown chat (with the open
  // transcript's busy state laid over it, as the tab markers have it) or a draft's agent, else the item's session.
  const shownChat = tabs.find((x) => x.id === conv) ?? null
  const chatNow = shownChat && liveBusy?.id === shownChat.id ? { ...shownChat, turn_in_flight: liveBusy.turnInFlight, awaiting_approval: liveBusy.awaitingApproval } : shownChat
  const draft = tabState.draft
  const draftAgent = draft ? (assistantAgents?.find((a) => a.key === draft.agent) ?? { key: draft.agent, name: draft.agent }) : null
  const who = dockWho(display, chatNow, draftAgent, agentRow ?? null)
  const topWho: DockTopLineWho | null = !who
    ? null
    : {
        icon: who.agent ? agentIcon(who.agent.icon) : Bot,
        name: who.agent ? agentLabel(who.agent, t('assistant.title')) : t('dock.tabs.agent'),
        word: who.kind === 'chat' ? (chatNow && who.state !== 'idle' ? chatWord(chatNow, t) : null) : agentRow ? sessionWord(agentRow, t) : null,
        meaning: who.meaning,
      }

  const general = !halves.assistant ? 'none' : display.shown.kind === 'general' ? 'shown' : 'listed'
  const list = useMemo(
    () => listModel(tabs, agents, tabState, unread, { live: liveBusy, general, agents: assistantAgents }),
    [tabs, agents, assistantAgents, tabState, unread, liveBusy, general],
  )
  const namespaceName = useCallback(
    (slug: string) => namespaces.find((ns) => ns.slug === slug)?.display_name ?? slug,
    [namespaces],
  )

  /** Closes the list and hands focus back to the top line. */
  const closeList = () => {
    setListOpen(false)
    topLineRef.current?.focus()
  }

  const onPickGeneral = () => {
    closeList()
    setError(null)
    pickGeneral()
  }

  // A pick switches the dock and leaves the page alone.
  const onPickRow = async (row: ListRow) => {
    closeList()
    setError(null)
    try {
      await pickRow(row)
    } catch (err) {
      setError(getLocalizedError(err, t, 'assistant.loadFailed'))
    }
  }

  // The way back to the page's item; a failed lookup shows under the top line and leaves the line and its
  // button, so the user can try again.
  const onShowPageItem = async () => {
    closeList()
    setError(null)
    try {
      // While the chat is kept the same button is "Follow the page": it turns the pin off, which shows the page's item.
      await (keep ? setKeep(false) : showPageItem())
    } catch (err) {
      setError(getLocalizedError(err, t, 'assistant.loadFailed'))
    }
  }

  // The pin: on keeps what shows; off shows the page's item, and a failed lookup shows under the top line as a pick's does.
  const onKeepToggle = async () => {
    setError(null)
    try {
      await setKeep(!keep)
    } catch (err) {
      setError(getLocalizedError(err, t, 'assistant.loadFailed'))
    }
  }

  const closeNow = async (ids: string[]) => {
    setDialog((d) => (d?.kind === 'chats' ? null : d))
    setError(null)
    try {
      await closeChats(ids)
    } catch (err) {
      setError(getLocalizedError(err, t, 'assistant.loadFailed'))
    }
  }

  // Idle chats close at once; if any is still replying (or waiting for an approval) it asks once
  // first, since closing stops it.
  const closeChatsById = (ids: string[]) => {
    const open = tabs.filter((x) => ids.includes(x.id))
    if (open.length === 0) return
    const busy = open.filter((x) =>
      liveBusy?.id === x.id ? liveBusy.turnInFlight || liveBusy.awaitingApproval : x.turn_in_flight || x.awaiting_approval,
    )
    const openIds = open.map((x) => x.id)
    if (busy.length > 0) setDialog({ kind: 'chats', ids: openIds, busyAgents: busyAgentNames(busy, t('assistant.title')) })
    else void closeNow(openIds)
  }
  const onCloseChat = (row: ListRow) => closeChatsById(row.chats.map((c) => c.id))
  const onCloseAgent = (row: ListRow) => setDialog({ kind: 'agent', row })
  const onCloseItem = (row: ListRow) => setDialog({ kind: 'item', row })
  const onCloseFinished = (rows: ListRow[]) => {
    const found = rows.map((r) => activeAgentRow(agents, r.item)).filter((a): a is MyAgentSession => !!a)
    const finished = finishedAgents(found)
    // The button shows for two or more, but the list can change between render and click.
    if (finished.length >= 2) setDialog({ kind: 'finished', agents: finished })
  }

  // The tab row's chat side picks: a failed lookup shows under the top line, as a list pick's does.
  const onChooseChat = async (agent: string) => {
    setError(null)
    try {
      await chooseChat(agent)
    } catch (err) {
      setError(getLocalizedError(err, t, 'assistant.loadFailed'))
    }
  }
  const tabsModel = useMemo(
    () =>
      shownRef
        ? dockTabs({
            item: shownRef,
            tabs,
            agents: assistantAgents,
            state: tabState,
            view: display.view,
            loom: display.loomTabShown,
            loomAgent: agentRow?.agent ?? null,
            unread,
            live: liveBusy,
          })
        : null,
    [shownRef, tabs, assistantAgents, tabState, display.view, display.loomTabShown, agentRow?.agent, unread, liveBusy],
  )

  const closeCopy = dialog?.kind === 'chats' ? closeBusyCopy(dialog.busyAgents) : null

  const hasActiveAgent = agents?.some((r) => !r.ended_at) ?? false
  // With nothing to list, the agents-only list says why: none running, still loading, or the load
  // failed. The assistant's list always holds General, so it only ever has nothing matching.
  const listEmptyText = halves.assistant
    ? null
    : agents
      ? t('agentDock.empty')
      : agentsError
        ? getLocalizedError(agentsError, t, 'agentDock.loadFailed')
        : t('dock.list.loadingAgents')

  return (
    <aside
      aria-label={t(labels.title)}
      className={DOCK_ASIDE_CLASS}
      style={dockWidthStyle(width)}
      data-testid="dock"
      // A page with unsaved text asks before a link here leaves it. A held click stops: a reply's link navigates by itself.
      onClickCapture={(e) => {
        if (guardLinkClick(e)) e.stopPropagation()
      }}
    >
      <AssistantResizeHandle
        width={width}
        onResize={onResize}
        onCommit={onCommit}
        onReset={onReset}
        label={t(labels.resize)}
        testId="dock-resize"
      />
      <DockTopLine
        shown={topLine}
        who={topWho}
        listId={listId}
        listOpen={listOpen}
        onToggleList={() => setListOpen(!listOpen)}
        hideLabel={t(labels.hide)}
        hideKeys={display.view === 'agent' ? 'Ctrl+;' : 'Ctrl+.'}
        onHide={() => setOpen(false)}
        expandPath={onWorkspace ? null : workspacePath(agentItem)}
        onExpand={() => {
          // A chat picked from the list shows on a one-off view; the workspace's route step would clear it and
          // hide the dock with the chat, so the view the user is looking at becomes the saved one first.
          if (display.view === 'assistant') chooseView('assistant')
        }}
        keep={keep}
        onKeep={() => void onKeepToggle()}
        elsewhere={mismatch.kind === 'elsewhere'}
        buttonRef={topLineRef}
      />
      {mismatch.kind === 'differs' && shownRef && (
        // Wraps rather than widens: at the dock's minimum width the text breaks and the button drops under it.
        <div
          role="status"
          data-testid="dock-mismatch"
          className="flex flex-wrap items-center gap-x-3 gap-y-1 border-b border-amber-200 bg-amber-50 px-4 py-2 text-xs text-amber-900 dark:border-amber-800/60 dark:bg-amber-900/20 dark:text-amber-200"
        >
          <span className="min-w-0 break-words">
            {t(keep ? 'dock.keep.line' : 'dock.mismatch.line', {
              shown: topLine.kind === 'item' ? topLine.displayId : `${shownRef.project_key}-${shownRef.number}`,
              page: `${mismatch.page.project_key}-${mismatch.page.number}`,
            })}
          </span>
          <button
            type="button"
            onClick={() => void onShowPageItem()}
            data-testid="dock-mismatch-back"
            className="rounded-md border border-amber-300 px-2 py-0.5 font-medium text-amber-900 hover:bg-amber-100 dark:border-amber-700 dark:text-amber-100 dark:hover:bg-amber-900/40"
          >
            {t(keep ? 'dock.keep.follow' : 'dock.mismatch.back')}
          </button>
        </div>
      )}
      {halves.assistant && tabsModel?.shown && (
        <DockTabs
          model={tabsModel}
          session={agentRow ?? null}
          onChooseChat={(agent) => void onChooseChat(agent)}
          onChooseLoom={() => chooseView('agent')}
          onCloseChat={(id) => closeChatsById([id])}
          screen={
            screenList.length > 0
              ? { number: screenList.reduce((n, x) => Math.max(n, x.number), 0), open: screenShown, narrow: !wide, onOpen: openScreen, onChat: showChat }
              : undefined
          }
        />
      )}
      {error && (
        <p className="border-b border-red-200 bg-red-50 px-4 py-2 text-xs text-red-700 dark:border-red-800/60 dark:bg-red-900/20 dark:text-red-300" role="alert">
          {error}
        </p>
      )}

      {/* The list lies over the item view, which stays mounted under it, so a half-typed message survives. */}
      <div className="relative flex min-h-0 flex-1 flex-col">
        {listOpen && (
          <DockList
            id={listId}
            model={list}
            label={t(labels.list)}
            filterLabel={t(labels.filter)}
            emptyText={listEmptyText}
            namespaceName={namespaceName}
            onPickGeneral={onPickGeneral}
            onPick={(row) => void onPickRow(row)}
            onCloseChat={onCloseChat}
            onCloseAgent={onCloseAgent}
            onCloseItem={onCloseItem}
            onCloseFinished={onCloseFinished}
            onDismiss={closeList}
          />
        )}

        {/* Below lg the screen takes the chat's place: the pane stays mounted, so its stream and a half-typed
            message carry on, and only its box is hidden. */}
        {halves.assistant && (
          <div className={screenShown && !wide ? 'hidden' : 'contents'}>
            <AssistantChatPane
              active={display.view === 'assistant'}
              onLiveBusy={setLiveBusy}
              pin={pin}
              screens={agentHasScreens ? screenList : undefined}
            />
          </div>
        )}
        {screenShown && conv && (
          <ScreenPanel
            conv={conv}
            screens={screenList}
            state={panelState}
            onState={onPanelState}
            onPick={holdPickFor}
            dockWidth={width}
            inline={!wide}
          />
        )}

        {display.view === 'agent' && (
          // Its content shrinks to fit. It scrolls only when even the smallest layout is taller than the
          // dock, so nothing ends up out of reach.
          <div className="flex min-h-0 flex-1 flex-col overflow-y-auto overscroll-contain px-4 py-3" data-testid="agent-view">
            {agentItem ? (
              <AgentSessionPane
                key={`${agentItem.namespace}/${agentItem.projectKey}-${agentItem.itemNumber}`}
                namespace={agentItem.namespace}
                projectKey={agentItem.projectKey}
                itemNumber={agentItem.itemNumber}
              />
            ) : agents && !hasActiveAgent ? (
              <p className="py-3 text-sm text-gray-500 dark:text-gray-400">{t('agentDock.empty')}</p>
            ) : !agents && agentsError ? (
              <p className="py-3 text-sm text-red-600 dark:text-red-400" role="alert">
                {getLocalizedError(agentsError, t, 'agentDock.loadFailed')}
              </p>
            ) : (
              // The list is loading, or its first agent is about to be shown.
              <div className="flex flex-1 items-center justify-center">
                <Spinner />
              </div>
            )}
          </div>
        )}
      </div>

      {dialog?.kind === 'agent' && (
        <CloseAgentModal
          projectKey={dialog.row.item.project_key}
          itemNumber={dialog.row.item.number}
          namespace={paneNamespace(dialog.row.item.namespace, activeNamespace?.slug)}
          onClose={() => setDialog(null)}
        />
      )}
      {dialog?.kind === 'finished' && <CloseFinishedModal agents={dialog.agents} onClose={() => setDialog(null)} />}
      {dialog?.kind === 'item' && (
        <CloseItemModal
          item={dialog.row.item}
          displayId={dialog.row.displayId}
          chatIds={dialog.row.chats.map((c) => c.id)}
          finished={dialog.row.badge === 'done'}
          onClose={() => setDialog(null)}
        />
      )}
      <Modal open={dialog?.kind === 'chats'} onClose={() => setDialog(null)} title={t('assistant.closeBusyTitle')}>
        {closeCopy && <p className="text-sm text-gray-700 dark:text-gray-300">{t(closeCopy.key, closeCopy.params)}</p>}
        <div className="mt-4 flex justify-end gap-2">
          <button
            type="button"
            onClick={() => setDialog(null)}
            className="rounded-md border border-gray-300 px-3 py-1.5 text-sm text-gray-700 hover:bg-gray-100 dark:border-gray-600 dark:text-gray-300 dark:hover:bg-gray-800"
          >
            {t('common.cancel')}
          </button>
          <button
            type="button"
            onClick={() => dialog?.kind === 'chats' && void closeNow(dialog.ids)}
            className="rounded-md bg-red-600 px-3 py-1.5 text-sm font-medium text-white hover:bg-red-700"
          >
            {t('assistant.closeAndStop')}
          </button>
        </div>
      </Modal>
    </aside>
  )
}
