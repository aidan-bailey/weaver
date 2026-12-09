import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { useLocation } from 'react-router-dom'
import { MessageSquareDashed, Plus } from 'lucide-react'
import type { AssistantStoredTag, AssistantTab } from '@/api/assistantTypes'
import { DOCK_ASIDE_CLASS, dockWidthStyle } from '@/components/ui/dockFrame'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { useAuth } from '@/contexts/AuthContext'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useLoomSettings, useMyAgentSessions } from '@/hooks/useAgentSession'
import { useSkillsInEffect } from '@/hooks/useAssistantSkills'
import { useAssistantPanel } from '@/hooks/useAssistantPanel'
import { useWorkflow } from '@/hooks/useWorkflows'
import { useWorkItem } from '@/hooks/useWorkItems'
import { useDockWidth } from '@/hooks/useDockWidth'
import {
  useAnswerAssistantApproval,
  useAssistantConversation,
  useAssistantStatus,
  useCreateItemConversation,
  useNewAssistantChat,
  useSendAssistantMessage,
} from '@/hooks/useAssistant'
import { dockAvailable, paneNamespace } from '@/utils/agentDock'
import { contextLabel, pageContextFromLocation } from '@/utils/assistantContext'
import { listModel, shownItem, type ListRow } from '@/utils/assistantList'
import { itemKey } from '@/utils/assistantTabs'
import { skillContextFor } from '@/utils/assistantSkills'
import { SEND_ERRORS_UNDER_BOX } from '@/utils/assistantTags'
import { addOptimisticUser, lastUserTurn } from '@/utils/assistantTranscript'
import { getErrorKey, getLocalizedError } from '@/utils/apiError'
import { itemPath } from '@/utils/globalView'
import { AssistantInput } from './AssistantInput'
import { AssistantList } from './AssistantList'
import { AssistantMessageList } from './AssistantMessageList'
import { AssistantResizeHandle } from './AssistantResizeHandle'
import { AssistantTopLine } from './AssistantTopLine'
import { ContextChip } from './ContextChip'
import { TempChatModal } from './TempChatModal'

const SIGN_IN_COMMAND = 'docker compose exec assistant claude auth login'
const WIDTH_PREF = 'assistant_width'

/** The docked assistant chat: a column at lg and up, an overlay below. Mount it only while open. */
export function AssistantPanel(): ReactElement {
  const { t } = useTranslation()
  const {
    setOpen, extras, tabs, tabState, selectTab, pickItem, listOpen, setListOpen, closeTab, adoptDraft, unread, generalId, tabsError, retryTabs, prefill, clearPrefill,
  } = useAssistantPanel()
  const location = useLocation()
  const status = useAssistantStatus(true)
  const { user } = useAuth()
  const { enabled: loomEnabled } = useLoomSettings()
  const { activeNamespace, namespaces } = useNamespaceContext()
  // The user's agents, for the list; read while the panel is open (it mounts only then). The
  // Agents dock reads the same cache entry.
  const { data: agents } = useMyAgentSessions(dockAvailable(loomEnabled, user))

  // The conversation on screen: the active tab's, or none for a draft (the
  // item's page is open but nothing was said about it yet) or for an item
  // whose chat is being asked for. General's id is the user's, so only a
  // missing user leaves nothing to load.
  const want = tabState.want
  const draft = want ? null : tabState.draft
  const conversationId = draft || want ? null : (tabState.activeId ?? generalId)
  const waitingForTabs = !draft && conversationId === null
  const shownTab = tabs.find((tab) => tab.id === conversationId)
  const shownRef = want ?? draft
  const pinnedItem = shownRef
    ? `${shownRef.project_key}-${shownRef.number}`
    : shownTab?.kind === 'item'
      ? shownTab.item?.display_id
      : undefined
  const { state: loadedState, setState, error: loadError, reload, loadOlder, olderStatus } = useAssistantConversation(true, conversationId)
  // The draft's first message is on screen from the send until its real tab
  // takes over, and only on the draft of the item it was sent from.
  const [draftPending, setDraftPending] = useState<{ item: string; text: string; tags: AssistantStoredTag[] } | null>(null)
  // It dies with the draft: once the real tab took over (or the draft went
  // away), a later draft of the same item must not show it again.
  const hasPending = draftPending !== null
  useEffect(() => {
    if (!draft && hasPending) setDraftPending(null)
  }, [draft, hasPending])
  const pending = draft && draftPending?.item === itemKey(draft) ? draftPending : null
  const state = useMemo(
    () => (loadedState && pending !== null ? addOptimisticUser(loadedState, pending.text, pending.tags) : loadedState),
    [loadedState, pending],
  )
  const send = useSendAssistantMessage()
  const createItemChat = useCreateItemConversation()
  const answer = useAnswerAssistantApproval()
  const newChat = useNewAssistantChat()
  const [actionError, setActionError] = useState<string | null>(null)
  // An unknown /skill shows under the input, where the text it is about stays.
  const [skillError, setSkillError] = useState<string | null>(null)
  const [confirmNew, setConfirmNew] = useState(false)
  const [tempOpen, setTempOpen] = useState(false)
  const [closing, setClosing] = useState<AssistantTab | null>(null)
  const listId = useId()
  const topLineRef = useRef<HTMLButtonElement>(null)
  // The open transcript knows whether its chat is busy sooner than the polled
  // tab list does: a reply that just ended must not look busy.
  const transcriptLoaded = state !== null
  const liveInFlight = state?.turnInFlight ?? false
  const pendingApproval = state?.items.some((i) => i.role === 'approval' && i.pending) ?? false
  const liveBusy = useMemo(
    () =>
      conversationId !== null && transcriptLoaded
        ? { id: conversationId, turnInFlight: liveInFlight, awaitingApproval: pendingApproval }
        : null,
    [conversationId, transcriptLoaded, liveInFlight, pendingApproval],
  )
  const list = useMemo(() => listModel(tabs, agents, tabState, unread, liveBusy), [tabs, agents, tabState, unread, liveBusy])

  // The top line names what shows: an item by its chat or agent row, else (a
  // draft made on an item page) by the item itself, read through
  // paneNamespace so the active namespace's page shares its cached query.
  const shown = useMemo(() => shownItem(tabState, tabs, agents), [tabState, tabs, agents])
  const titleItem = shown && shown.title === null ? shown.item : null
  const { data: titleWorkItem } = useWorkItem(
    titleItem?.project_key ?? '',
    titleItem?.number ?? 0,
    titleItem ? paneNamespace(titleItem.namespace, activeNamespace?.slug) : undefined,
  )
  const topLine = shown
    ? {
        displayId: shown.displayId,
        title: shown.title ?? titleWorkItem?.title ?? null,
        path: itemPath(shown.item.namespace, shown.item.project_key, shown.item.number),
      }
    : null
  const namespaceName = useCallback(
    (slug: string) => namespaces.find((ns) => ns.slug === slug)?.display_name ?? slug,
    [namespaces],
  )

  const { width, onResize, onCommit, onReset } = useDockWidth(WIDTH_PREF)

  const pc = useMemo(
    () => pageContextFromLocation(location.pathname, location.search, extras),
    [location.pathname, location.search, extras],
  )
  const pcKey = JSON.stringify(pc)
  // On a workflow's actions page the chip names the workflow. The query is
  // the page's own (same key), so this reads the cache, not a second request.
  const workflowName = useWorkflow(pc?.page === 'workflow_actions' ? (pc.workflow_id ?? '') : '').data?.name
  const pageLabel =
    pc?.page === 'workflow_actions'
      ? workflowName
        ? t('assistant.context.workflowActions', { name: workflowName })
        : t('assistant.context.workflowActionsUnnamed')
      : contextLabel(pc)
  // The chip's × leaves out this page's context for the next message only.
  const [droppedFor, setDroppedFor] = useState<string | null>(null)
  const dropped = droppedFor === pcKey

  const signedOut = status.data?.reachable === true && !status.data.signed_in
  const unreachable = status.isError || status.data?.reachable === false
  const turnInFlight = state?.turnInFlight ?? false

  const skillContext = skillContextFor(shownTab, draft, pc, dropped)
  const { data: skills } = useSkillsInEffect(skillContext.namespace, skillContext.projectKey, true)

  const lastUser = useMemo(() => lastUserTurn(state?.items ?? []), [state])

  const reportSendError = (err: unknown) => {
    const key = getErrorKey(err)
    if (key && SEND_ERRORS_UNDER_BOX.includes(key)) {
      setSkillError(getLocalizedError(err, t, 'assistant.sendFailed'))
    } else if (key !== 'assistant_turn_in_flight') {
      setActionError(getLocalizedError(err, t, 'assistant.sendFailed'))
    }
  }

  /** Resolves true when the message was accepted, so the input can clear. */
  const doSend = async (text: string, tagged: AssistantStoredTag[] = []): Promise<boolean> => {
    const tags = tagged.map((tag) => tag.ref)
    setActionError(null)
    setSkillError(null)
    if (draft) {
      // The draft's first message creates the item's chat. The real tab takes
      // over once the message is stored, so its load shows it; after a failed
      // send the chat still exists, so it takes over then too.
      let tab: AssistantTab
      setDraftPending({ item: itemKey(draft), text, tags: tagged })
      try {
        tab = await createItemChat.mutateAsync(draft)
      } catch (err) {
        setDraftPending(null)
        reportSendError(err)
        return false
      }
      let sent = true
      try {
        await send.mutateAsync({ conversationId: tab.id, text, context: null, tags })
      } catch (err) {
        sent = false
        reportSendError(err)
      }
      adoptDraft(tab)
      return sent
    }
    if (conversationId === null) return false
    // An item's chat is about that item; only General sends the page.
    const context = shownTab?.kind === 'item' || dropped ? null : pc
    setDroppedFor(null)
    setState((s) => addOptimisticUser(s, text, tagged))
    try {
      await send.mutateAsync({ conversationId, text, context, tags })
      return true
    } catch (err) {
      reportSendError(err)
      reload() // drops the optimistic message, or shows the turn already running
      return false
    }
  }

  const doAnswer = async (approvalId: string, allow: boolean, forChat: boolean) => {
    if (conversationId === null) return
    setActionError(null)
    try {
      await answer.mutateAsync({ conversationId, approvalId, allow, forChat })
    } catch (err) {
      if (getErrorKey(err) === 'assistant_approval_gone') {
        reload() // the card collapses to what really happened
        return
      }
      setActionError(getLocalizedError(err, t, 'assistant.sendFailed'))
    }
  }

  const startNewChat = async () => {
    setConfirmNew(false)
    if (conversationId === null) return
    setActionError(null)
    try {
      await newChat.mutateAsync(conversationId)
    } catch (err) {
      setActionError(getLocalizedError(err, t, 'assistant.loadFailed'))
    }
    reload()
  }

  /** Closes the list and hands focus back to the top line. */
  const closeList = () => {
    setListOpen(false)
    topLineRef.current?.focus()
  }

  const onPickGeneral = () => {
    closeList()
    setActionError(null)
    setSkillError(null)
    selectTab(null)
  }

  // A pick switches the panel and leaves the page alone.
  const onPickRow = async (row: ListRow) => {
    closeList()
    setActionError(null)
    setSkillError(null)
    try {
      await pickItem(row.item, row.chatId)
    } catch (err) {
      setActionError(getLocalizedError(err, t, 'assistant.loadFailed'))
    }
  }

  const closeNow = async (id: string) => {
    setClosing(null)
    setActionError(null)
    try {
      await closeTab(id)
    } catch (err) {
      setActionError(getLocalizedError(err, t, 'assistant.loadFailed'))
    }
  }

  // An idle chat closes at once; one still replying (or waiting for an
  // approval) asks first, since closing stops it.
  const onCloseChat = (row: ListRow) => {
    const open = tabs.find((x) => x.id === row.chatId)
    if (!open) return
    const busy =
      liveBusy?.id === open.id ? liveBusy.turnInFlight || liveBusy.awaitingApproval : open.turn_in_flight || open.awaiting_approval
    if (busy) setClosing(open)
    else void closeNow(open.id)
  }

  const onNewChat = () => {
    if (state && state.items.length > 0 && state.turnInFlight) setConfirmNew(true)
    else void startNewChat()
  }

  return (
    <aside
      aria-label={t('assistant.title')}
      className={DOCK_ASIDE_CLASS}
      style={dockWidthStyle(width)}
      data-testid="assistant-panel"
    >
      <AssistantResizeHandle width={width} onResize={onResize} onCommit={onCommit} onReset={onReset} />
      <AssistantTopLine
        shown={topLine}
        listId={listId}
        listOpen={listOpen}
        onToggleList={() => setListOpen(!listOpen)}
        onClose={() => setOpen(false)}
        buttonRef={topLineRef}
      />

      {/* The list lies over the chat, which stays mounted under it, so a half-typed message survives. */}
      <div className="relative flex min-h-0 flex-1 flex-col">
        {listOpen && (
          <AssistantList
            id={listId}
            model={list}
            namespaceName={namespaceName}
            onPickGeneral={onPickGeneral}
            onPick={(row) => void onPickRow(row)}
            onCloseChat={onCloseChat}
            onDismiss={closeList}
          />
        )}

        {signedOut && (
          <div className="border-b border-amber-200 bg-amber-50 px-4 py-3 text-sm text-amber-900 dark:border-amber-800/60 dark:bg-amber-900/20 dark:text-amber-200" role="status">
            <p>{t('assistant.notSignedIn')}</p>
            <code className="mt-1 block select-all rounded bg-white/70 px-2 py-1 font-mono text-xs dark:bg-black/30">{SIGN_IN_COMMAND}</code>
          </div>
        )}
        {unreachable && (
          <div className="flex items-center gap-2 border-b border-red-200 bg-red-50 px-4 py-3 text-sm text-red-700 dark:border-red-800/60 dark:bg-red-900/20 dark:text-red-300" role="alert">
            <span className="flex-1">{t('assistant.unreachable')}</span>
            <button type="button" onClick={() => void status.refetch()} className="font-medium underline hover:no-underline">
              {t('assistant.retry')}
            </button>
          </div>
        )}

        {tabsError !== null && (
          <div className="flex items-center gap-2 border-b border-red-200 bg-red-50 px-4 py-3 text-sm text-red-700 dark:border-red-800/60 dark:bg-red-900/20 dark:text-red-300" role="alert">
            <span className="flex-1">{getLocalizedError(tabsError, t, 'assistant.loadFailed')}</span>
            <button type="button" onClick={retryTabs} className="font-medium underline hover:no-underline">
              {t('assistant.retry')}
            </button>
          </div>
        )}

        {state && !waitingForTabs ? (
          <AssistantMessageList
            items={state.items}
            partial={state.partial}
            turnInFlight={turnInFlight}
            answering={answer.isPending}
            onAnswer={(approvalId, allow, forChat) => void doAnswer(approvalId, allow, forChat)}
            onRetry={lastUser?.text && !turnInFlight ? () => void doSend(lastUser.text, lastUser.tags) : null}
            onLoadOlder={state.olderCursor ? () => void loadOlder() : null}
            olderStatus={olderStatus}
            webUrl={status.data?.web_url}
          />
        ) : loadError ? (
          <p className="flex-1 px-4 py-6 text-sm text-red-600 dark:text-red-400">{getLocalizedError(loadError, t, 'assistant.loadFailed')}</p>
        ) : (
          <div className="flex flex-1 items-center justify-center">
            <Spinner />
          </div>
        )}

        <footer className="space-y-2 border-t border-gray-200 px-4 py-3 dark:border-gray-700">
          {actionError && <p className="text-xs text-red-600 dark:text-red-400" role="alert">{actionError}</p>}
          <div className="flex items-center gap-1">
            <div className="min-w-0 flex-1">
              <ContextChip
                label={pinnedItem ?? pageLabel}
                dropped={dropped}
                onDrop={() => setDroppedFor(pcKey)}
                pinned={pinnedItem !== undefined}
              />
            </div>
            <button
              type="button"
              onClick={onNewChat}
              disabled={newChat.isPending || conversationId === null}
              className="flex shrink-0 items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-gray-600 hover:bg-gray-100 disabled:opacity-50 dark:text-gray-300 dark:hover:bg-gray-800"
            >
              <Plus className="h-3.5 w-3.5" aria-hidden />
              {t('assistant.newChat')}
            </button>
            <button
              type="button"
              onClick={() => setTempOpen(true)}
              disabled={signedOut || unreachable}
              className="flex shrink-0 items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-gray-600 hover:bg-gray-100 disabled:opacity-50 dark:text-gray-300 dark:hover:bg-gray-800"
            >
              <MessageSquareDashed className="h-3.5 w-3.5" aria-hidden />
              {t('assistant.tempChat')}
            </button>
          </div>
          <AssistantInput
            busy={turnInFlight}
            disabled={!state || waitingForTabs || signedOut || unreachable}
            onSend={doSend}
            error={skillError}
            onEdit={() => setSkillError(null)}
            skills={skills}
            prefill={prefill}
            onPrefillApplied={clearPrefill}
            tagContext={skillContext}
          />
        </footer>
      </div>

      {/* Mounted only while open, so each open is a fresh chat and closing deletes it. */}
      {tempOpen && <TempChatModal onClose={() => setTempOpen(false)} />}

      <Modal open={confirmNew} onClose={() => setConfirmNew(false)} title={t('assistant.newChat')}>
        <p className="text-sm text-gray-700 dark:text-gray-300">{t('assistant.newChatConfirm')}</p>
        <div className="mt-4 flex justify-end gap-2">
          <button
            type="button"
            onClick={() => setConfirmNew(false)}
            className="rounded-md border border-gray-300 px-3 py-1.5 text-sm text-gray-700 hover:bg-gray-100 dark:border-gray-600 dark:text-gray-300 dark:hover:bg-gray-800"
          >
            {t('common.cancel')}
          </button>
          <button
            type="button"
            onClick={() => void startNewChat()}
            className="rounded-md bg-red-600 px-3 py-1.5 text-sm font-medium text-white hover:bg-red-700"
          >
            {t('assistant.newChat')}
          </button>
        </div>
      </Modal>

      <Modal open={closing !== null} onClose={() => setClosing(null)} title={t('assistant.closeBusyTitle')}>
        <p className="text-sm text-gray-700 dark:text-gray-300">{t('assistant.closeBusyConfirm')}</p>
        <div className="mt-4 flex justify-end gap-2">
          <button
            type="button"
            onClick={() => setClosing(null)}
            className="rounded-md border border-gray-300 px-3 py-1.5 text-sm text-gray-700 hover:bg-gray-100 dark:border-gray-600 dark:text-gray-300 dark:hover:bg-gray-800"
          >
            {t('common.cancel')}
          </button>
          <button
            type="button"
            onClick={() => closing && void closeNow(closing.id)}
            className="rounded-md bg-red-600 px-3 py-1.5 text-sm font-medium text-white hover:bg-red-700"
          >
            {t('assistant.closeAndStop')}
          </button>
        </div>
      </Modal>
    </aside>
  )
}
