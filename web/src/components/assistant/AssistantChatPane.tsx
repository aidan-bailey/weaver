import { useEffect, useMemo, useRef, useState } from 'react'
import type { ReactElement, ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { useLocation } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { MessageSquareDashed, Plus } from 'lucide-react'
import {
  ASSISTANT_AGENT_KEY,
  type AssistantAgentRef,
  type AssistantScreen,
  type AssistantStoredTag,
  type AssistantTab,
} from '@/api/assistantTypes'
import type { MessageBoxHandle } from '@/components/chat/MessageBox'
import { WaitingRows } from '@/components/chat/WaitingRows'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { useScreens } from '@/contexts/ScreensContext'
import { useAssistantBox } from '@/hooks/useAssistantBox'
import { useSkillsInEffect } from '@/hooks/useAssistantSkills'
import { useAssistantWaiting } from '@/hooks/useAssistantWaiting'
import { useDockActions, useDockFrame, useDockLists } from '@/hooks/useDock'
import { useWorkflow } from '@/hooks/useWorkflows'
import {
  ASSISTANT_AGENTS_KEY,
  useAnswerAssistantApproval,
  useAssistantConversation,
  useAssistantStatus,
  useCreateItemConversation,
  useNewAssistantChat,
  useSendAssistantMessage,
} from '@/hooks/useAssistant'
import { contextLabel, pageContextFromLocation } from '@/utils/assistantContext'
import type { LiveTabState } from '@/utils/assistantList'
import { chatKey, shownConversation } from '@/utils/assistantTabs'
import { agentLabel } from '@/utils/agentIcons'
import { skillContextFor } from '@/utils/assistantSkills'
import { openAt, openNewest, screenForTitle } from '@/utils/screenPanel'
import { picksForSend, storedPicks, type HeldPick } from '@/utils/screenPicks'
import { drawSend, lastUserTurn, newSendKey, waitsForApproval } from '@/utils/assistantTranscript'
import { sendErrorText } from '@/utils/assistantWaiting'
import { getErrorKey, getLocalizedError } from '@/utils/apiError'
import type { ChatSendMode } from '@/utils/sendMode'
import { AssistantInput } from './AssistantInput'
import { AssistantMessageList } from './AssistantMessageList'
import { ContextChip } from './ContextChip'
import { PickChips } from './PickChips'
import { TempChatModal } from './TempChatModal'

const NO_PICKS: HeldPick[] = []
const SIGN_IN_COMMAND = 'docker compose exec assistant claude auth login'

interface AssistantChatPaneProps {
  /** The dock shows the assistant view. Hidden, the pane stays mounted, so a half-typed message survives a switch, but streams nothing. */
  active: boolean
  /** What the open transcript knows about its chat being busy, for the list's markers and the close confirm; null while hidden. */
  onLiveBusy: (live: LiveTabState | null) => void
  /** The item's agent's waiting question, pinned at the top of the view; null when none shows. */
  pin?: ReactNode
  /**
   * The shown chat's screens, set only for an agent that can show them: the `show_screen` line in the transcript
   * opens one. The dock reads the list, so the Assistant makes no request for it.
   */
  screens?: AssistantScreen[]
}

/** The dock's assistant view: the chat for the item it shows, or General, with its input. */
export function AssistantChatPane({ active, onLiveBusy, pin, screens }: AssistantChatPaneProps): ReactElement {
  const { t } = useTranslation()
  const { extras, tabs, tabState, generalId, tabsError, prefill } = useDockLists()
  const { adoptDraft, retryTabs, clearPrefill } = useDockActions()
  const { assistantAgents } = useDockFrame()
  const queryClient = useQueryClient()
  const { picks: heldPicks, dropPickFor, sendingFor, sendEndedFor, dropSentFor, forgetChat, setPanel } = useScreens()
  const location = useLocation()
  const status = useAssistantStatus(active)

  // The conversation on screen: the active tab's, or none for a draft (the
  // item's page is open but nothing was said about it yet), for an item
  // whose chat is being asked for, or for a bare item (the agent view's,
  // until this view asks for it). General's id is the user's, so only a
  // missing user leaves nothing to load.
  const want = tabState.want
  const draft = want ? null : tabState.draft
  const bare = tabState.bare
  const conversationId = shownConversation(tabState, generalId)
  const waitingForTabs = !draft && conversationId === null
  const shownTab = tabs.find((tab) => tab.id === conversationId)
  const shownRef = want ?? draft?.item ?? bare
  // The agent on screen: the draft's, the Assistant for an item asked for or shown bare, else the
  // shown tab's. Its ref comes from the tab, else the agents list, else the key alone.
  const agentKey = draft ? draft.agent : (want || bare ? ASSISTANT_AGENT_KEY : (shownTab?.agent.key ?? ASSISTANT_AGENT_KEY))
  const agentRef: AssistantAgentRef =
    (shownTab?.agent.key === agentKey ? shownTab.agent : undefined) ??
    assistantAgents?.find((a) => a.key === agentKey) ?? { key: agentKey, name: agentKey }
  const agentName = agentKey === ASSISTANT_AGENT_KEY ? undefined : agentLabel(agentRef, t('assistant.title'))
  // Only an item tab carries an item, so General and the temp chat pin nothing.
  const pinnedItem = shownRef ? `${shownRef.project_key}-${shownRef.number}` : shownTab?.item?.display_id
  const { state: loadedState, sends, error: loadError, reload, loadOlder, olderStatus, beginSend, acceptSend, dropSend } =
    useAssistantConversation(active, conversationId)
  // The draft's first message is on screen from the send until its real tab
  // takes over (where it is a send of that chat), and only on the draft of the
  // item it was sent from.
  const [draftPending, setDraftPending] = useState<{ chat: string; key: string; text: string; tags: AssistantStoredTag[] } | null>(null)
  // It dies with the draft: once the real tab took over (or the draft went
  // away), a later draft of the same item must not show it again.
  const hasPending = draftPending !== null
  useEffect(() => {
    if (!draft && hasPending) setDraftPending(null)
  }, [draft, hasPending])
  const pending = draft && draftPending?.chat === chatKey(draft.item, draft.agent) ? draftPending : null
  const state = useMemo(
    () => (loadedState && pending !== null ? drawSend(loadedState, pending) : loadedState),
    [loadedState, pending],
  )
  const waits = useAssistantWaiting(conversationId, state, sends, reload)
  const box = useAssistantBox(state, waits)
  const boxRef = useRef<MessageBoxHandle>(null)
  const send = useSendAssistantMessage()
  const createItemChat = useCreateItemConversation()
  const answer = useAnswerAssistantApproval()
  const newChat = useNewAssistantChat()
  const [actionError, setActionError] = useState<string | null>(null)
  // A failed send shows under the box, where its text is put back.
  const [sendError, setSendError] = useState<string | null>(null)
  // Each send bumps it, so the transcript scrolls to the message.
  const [sentCount, setSentCount] = useState(0)
  // Both errors belong to the chat they came from: the pane stays mounted across picks, so showing
  // another chat drops them. A chat is its item and agent (a draft and the chat its first send creates
  // are one), or General; null while the shown chat is not listed yet, which keeps them as they are.
  const errorsFor = shownRef
    ? chatKey(shownRef, agentKey)
    : shownTab
      ? shownTab.kind === 'item' && shownTab.item
        ? chatKey(shownTab.item, agentKey)
        : shownTab.id
      : null
  const [errorsShownFor, setErrorsShownFor] = useState(errorsFor)
  if (errorsFor !== null && errorsShownFor !== errorsFor) {
    setErrorsShownFor(errorsFor)
    setActionError(null)
    setSendError(null)
  }
  const [confirmNew, setConfirmNew] = useState(false)
  const [tempOpen, setTempOpen] = useState(false)
  // The open transcript knows whether its chat is busy sooner than the polled
  // tab list does: a reply that just ended must not look busy.
  const transcriptLoaded = state !== null
  const liveInFlight = state?.turnInFlight ?? false
  const pendingApproval = state !== null && waitsForApproval(state)
  const liveBusy = useMemo(
    () =>
      conversationId !== null && transcriptLoaded
        ? { id: conversationId, turnInFlight: liveInFlight, awaitingApproval: pendingApproval }
        : null,
    [conversationId, transcriptLoaded, liveInFlight, pendingApproval],
  )
  useEffect(() => onLiveBusy(active ? liveBusy : null), [active, liveBusy, onLiveBusy])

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

  const skillContext = skillContextFor(shownTab, draft?.item ?? null, pc, dropped)
  const { data: skills } = useSkillsInEffect(skillContext.namespace, skillContext.projectKey, active)

  // The picks waiting for the next send: the shown chat's, never a draft's (a draft has no screens yet).
  const held = !draft && conversationId !== null ? heldPicks(conversationId) : NO_PICKS

  const lastUser = useMemo(() => lastUserTurn(state?.items ?? []), [state])

  /**
   * Resolves true when the message was accepted; on false the box puts the text back. The options are an object, or
   * the box's mode could land in `withPicks` with nothing to say so.
   */
  const doSend = async (
    text: string,
    tagged: AssistantStoredTag[] = [],
    { mode = null, withPicks = true }: { mode?: ChatSendMode | null; withPicks?: boolean } = {},
  ): Promise<boolean> => {
    // Shown under the box, where the failed message's text is back.
    const reportSendError = (err: unknown) => setSendError(sendErrorText(err, mode, t))
    setSentCount((n) => n + 1)
    waits.clearNotice()
    const tags = tagged.map((tag) => tag.ref)
    setActionError(null)
    setSendError(null)
    if (draft) {
      // The draft's first message creates the item's chat, then is a send of
      // that chat, so the real tab shows it while it loads. After a failed send
      // the chat still exists, so it takes over then too.
      let tab: AssistantTab
      setDraftPending({ chat: chatKey(draft.item, draft.agent), key: newSendKey(), text, tags: tagged })
      try {
        tab = await createItemChat.mutateAsync({ item: draft.item, agent: draft.agent })
      } catch (err) {
        setDraftPending(null)
        // The agent was deleted under the draft: the list refetches, so + drops it.
        if (getErrorKey(err) === 'assistant_agent_unknown') void queryClient.invalidateQueries({ queryKey: ASSISTANT_AGENTS_KEY })
        reportSendError(err)
        return false
      }
      const key = beginSend(tab.id, text, tagged, [], mode)
      let sent = true
      try {
        const answered = await send.mutateAsync({ conversationId: tab.id, text, context: null, tags, mode })
        acceptSend(key, answered)
      } catch (err) {
        sent = false
        dropSend(key)
        setDraftPending(null)
        reportSendError(err)
        reload() // the tab may have taken over mid-send and read the message the server took out again
      }
      adoptDraft(tab)
      return sent
    }
    if (conversationId === null) return false
    // An item's chat is about that item; only General sends the page.
    const context = shownTab?.kind === 'item' || dropped ? null : pc
    setDroppedFor(null)
    // Retry sends the last message again, not what was clicked since. The picks go with a message once the
    // send was accepted; a failed send keeps them held.
    const sentPicks = withPicks ? held : NO_PICKS
    const key = beginSend(conversationId, text, tagged, storedPicks(sentPicks), mode)
    sendingFor(conversationId, sentPicks)
    try {
      const answered = await send.mutateAsync({ conversationId, text, context, tags, picks: picksForSend(sentPicks), mode })
      acceptSend(key, answered)
      dropSentFor(conversationId, sentPicks)
      return true
    } catch (err) {
      sendEndedFor(conversationId, sentPicks)
      dropSend(key)
      reportSendError(err)
      reload() // shows the real turn state, and lets go of a message the server took out again
      return false
    }
  }

  // A `show_screen` line opens the screen it names: the newest one with its title, else the newest.
  const onOpenScreen =
    screens && conversationId !== null
      ? (title: string) => {
          const id = screenForTitle(screens, title)
          setPanel(conversationId, (s) => (id ? openAt(s, id) : openNewest(s, screens)))
        }
      : undefined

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
    waits.clearNotice()
    try {
      await newChat.mutateAsync(conversationId)
      forgetChat(conversationId)
    } catch (err) {
      setActionError(getLocalizedError(err, t, 'assistant.loadFailed'))
    }
    reload()
  }

  const onNewChat = () => {
    if (state && state.items.length > 0 && state.turnInFlight) setConfirmNew(true)
    else void startNewChat()
  }

  return (
    <div className={active ? 'flex min-h-0 flex-1 flex-col' : 'hidden'} data-testid="assistant-view">
        {pin}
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
            tools={state.tools}
            approvalWaits={pendingApproval}
            answering={answer.isPending}
            onAnswer={(approvalId, allow, forChat) => void doAnswer(approvalId, allow, forChat)}
            onRetry={lastUser?.text && !turnInFlight ? () => void doSend(lastUser.text, lastUser.tags, { withPicks: false }) : null}
            onLoadOlder={state.olderCursor ? () => void loadOlder() : null}
            olderStatus={olderStatus}
            sentCount={sentCount}
            webUrl={status.data?.web_url}
            agentName={agentName}
            onOpenScreen={onOpenScreen}
            waiting={
              <WaitingRows
                rows={waits.rows}
                actions={waits.actions}
                working={turnInFlight && state.canSteer}
                acting={waits.acting}
                errorFallback="assistant.sendFailed"
                takeFocus={() => boxRef.current?.takeFocus()}
              />
            }
            waitingRows={waits.rows}
          />
        ) : loadError ? (
          <p className="flex-1 px-4 py-6 text-sm text-red-600 dark:text-red-400">{getLocalizedError(loadError, t, 'assistant.loadFailed')}</p>
        ) : (
          <div className="flex flex-1 items-center justify-center" data-testid="assistant-loading">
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
            boxRef={boxRef}
            {...box}
            disabled={!state || waitingForTabs || signedOut || unreachable}
            onSend={doSend}
            notice={waits.notice}
            error={sendError}
            onEdit={() => setSendError(null)}
            skills={skills}
            prefill={prefill}
            onPrefillApplied={clearPrefill}
            tagContext={skillContext}
            agentName={agentName}
            extraChips={
              conversationId !== null && (
                <PickChips picks={held} onRemove={(index) => dropPickFor(conversationId, index)} />
              )
            }
            allowEmpty={held.length > 0}
          />
        </footer>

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

    </div>
  )
}
