import { useEffect, useMemo, useRef, useState } from 'react'
import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { X } from 'lucide-react'
import { AssistantStreamError, closeAssistantConversation } from '@/api/assistant'
import type { AssistantStoredTag } from '@/api/assistantTypes'
import type { MessageBoxHandle } from '@/components/chat/MessageBox'
import { WaitingRows } from '@/components/chat/WaitingRows'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { useAssistantBox } from '@/hooks/useAssistantBox'
import { useSkillsInEffect } from '@/hooks/useAssistantSkills'
import { useAssistantWaiting } from '@/hooks/useAssistantWaiting'
import {
  useAnswerAssistantApproval,
  useAssistantConversation,
  useAssistantStatus,
  useCreateTempConversation,
  useSendAssistantMessage,
} from '@/hooks/useAssistant'
import { drawSend, lastUserTurn, newSendKey, waitsForApproval } from '@/utils/assistantTranscript'
import { escapeAction } from '@/utils/assistantBox'
import { sendErrorText } from '@/utils/assistantWaiting'
import { getErrorKey, getLocalizedError } from '@/utils/apiError'
import type { ChatSendMode } from '@/utils/sendMode'
import { AssistantInput } from './AssistantInput'
import { AssistantMessageList } from './AssistantMessageList'

/** No page context: @ search ranks nothing first. */
const NO_TAG_CONTEXT = {}

/** The temp chat's conversation was deleted on the server (closed elsewhere, or swept). */
function isGone(err: unknown): boolean {
  return getErrorKey(err) === 'assistant_conversation_not_found' || (err instanceof AssistantStreamError && err.status === 404)
}

/**
 * The throwaway chat the panel's Temp chat button opens: its own conversation
 * on the temp model settings, with no page context. The panel mounts it only
 * while open, so every open starts fresh; unmounting (the × or Escape, or the
 * panel closing) deletes the conversation. The backdrop does not close it, so a
 * stray click cannot lose the chat, and Escape first stops a running reply that
 * can be stopped, wherever the focus is. The first message's can't until the
 * chat is read (nothing says before that it can be stopped), so Escape closes
 * the chat then, as it does on an older runner.
 */
export function TempChatModal({ onClose }: { onClose: () => void }): ReactElement {
  const { t } = useTranslation()
  const status = useAssistantStatus(true)
  // null until the first message creates the conversation.
  const [conversationId, setConversationId] = useState<string | null>(null)
  // The first message, on screen while its conversation is created; from then on it is a send of that chat.
  const [pending, setPending] = useState<{ key: string; text: string; tags: AssistantStoredTag[] } | null>(null)
  const [ended, setEnded] = useState(false)
  const [actionError, setActionError] = useState<string | null>(null)
  // A failed send shows under the box, where its text is put back.
  const [sendError, setSendError] = useState<string | null>(null)
  // Each send bumps it, so the transcript scrolls to the message.
  const [sentCount, setSentCount] = useState(0)
  const { state: loadedState, sends, error: loadError, reload, loadOlder, olderStatus, beginSend, acceptSend, dropSend } =
    useAssistantConversation(true, conversationId)
  const state = useMemo(
    () => (loadedState && pending !== null ? drawSend(loadedState, pending) : loadedState),
    [loadedState, pending],
  )
  const createTemp = useCreateTempConversation()
  const waits = useAssistantWaiting(conversationId, state, sends, reload)
  const box = useAssistantBox(state, waits, createTemp.isPending)
  const boxRef = useRef<MessageBoxHandle>(null)
  const send = useSendAssistantMessage()
  const answer = useAnswerAssistantApproval()
  // No page context: only global and personal skills apply.
  const { data: skills } = useSkillsInEffect(undefined, undefined, true)

  // The conversation to delete on unmount, and whether a create that resolves
  // late still has a modal to adopt it.
  const idRef = useRef<string | null>(null)
  const mountedRef = useRef(false)
  useEffect(() => {
    mountedRef.current = true // StrictMode runs this twice, after a cleanup
    return () => {
      mountedRef.current = false
      if (idRef.current) void closeAssistantConversation(idRef.current).catch(() => {}) // the sweep catches leftovers
    }
  }, [])

  const adopt = (id: string | null) => {
    idRef.current = id
    setConversationId(id)
  }

  // Deleted behind the modal's back: say so; the next message starts a new chat.
  const markEnded = () => {
    adopt(null)
    setEnded(true)
  }
  const gone = loadError !== null && isGone(loadError)
  useEffect(() => {
    if (!gone) return
    idRef.current = null
    setConversationId(null)
    setEnded(true)
  }, [gone])

  /** Resolves true when the message was accepted; on false the box puts the text back. */
  const doSend = async (
    text: string,
    tagged: AssistantStoredTag[] = [],
    { mode = null }: { mode?: ChatSendMode | null } = {},
  ): Promise<boolean> => {
    // Shown under the box, where the failed message's text is back.
    const reportSendError = (err: unknown) => setSendError(sendErrorText(err, mode, t))
    setSentCount((n) => n + 1)
    waits.clearNotice()
    setActionError(null)
    setSendError(null)
    const tags = tagged.map((tag) => tag.ref)
    if (conversationId === null) {
      // The first message creates the chat, then is a send of it, so the chat
      // shows it while it loads. After a failed send the chat still exists, so
      // it takes over then too.
      setPending({ key: newSendKey(), text, tags: tagged })
      let id: string
      try {
        id = (await createTemp.mutateAsync()).id
      } catch (err) {
        setPending(null)
        reportSendError(err)
        return false
      }
      if (!mountedRef.current) {
        void closeAssistantConversation(id).catch(() => {})
        return false
      }
      // Known to the unmount cleanup from here on: a modal closed while the send
      // is still in flight must delete the chat too.
      idRef.current = id
      const key = beginSend(id, text, tagged, [], mode)
      let sent = true
      try {
        const answered = await send.mutateAsync({ conversationId: id, text, context: null, tags, mode })
        acceptSend(key, answered)
      } catch (err) {
        sent = false
        dropSend(key)
        reportSendError(err)
      }
      if (!mountedRef.current) return false // closed meanwhile: the cleanup deleted it
      setPending(null)
      setEnded(false)
      adopt(id)
      return sent
    }
    const key = beginSend(conversationId, text, tagged, [], mode)
    try {
      const answered = await send.mutateAsync({ conversationId, text, context: null, tags, mode })
      acceptSend(key, answered)
      return true
    } catch (err) {
      dropSend(key)
      if (isGone(err)) {
        markEnded()
        return false
      }
      reportSendError(err)
      reload() // shows the real turn state, and lets go of a message the server took out again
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
        reload()
        return
      }
      setActionError(getLocalizedError(err, t, 'assistant.sendFailed'))
    }
  }

  const turnInFlight = state?.turnInFlight ?? false
  const lastUser = useMemo(() => lastUserTurn(state?.items ?? []), [state])

  // An Escape that nothing in the box took.
  const onEscape = (e: KeyboardEvent) => {
    const action = escapeAction(box.stop, e)
    if (action === 'stop') waits.stop()
    else if (action === 'close') onClose()
  }

  return (
    <Modal open onClose={onClose} onEscape={onEscape} dismissable={false} label={t('assistant.tempChat')} className="flex h-[min(80dvh,40rem)] flex-col !overflow-hidden !p-0">
      <div className="flex min-h-0 flex-1 flex-col" data-testid="assistant-temp-chat">
        <header className="flex items-start gap-3 border-b border-gray-200 px-4 py-3 dark:border-gray-700">
          <div className="min-w-0 flex-1">
            <h2 className="text-base font-semibold text-gray-900 dark:text-gray-100">{t('assistant.tempChat')}</h2>
            <p className="mt-0.5 text-xs text-gray-500 dark:text-gray-400">{t('assistant.tempChatHint')}</p>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label={t('assistant.tempChatClose')}
            className="rounded-md p-1 text-gray-400 hover:bg-gray-100 hover:text-gray-600 dark:hover:bg-gray-700 dark:hover:text-gray-300"
          >
            <X className="h-5 w-5" />
          </button>
        </header>

        {ended && (
          <p className="border-b border-amber-200 bg-amber-50 px-4 py-2 text-xs text-amber-900 dark:border-amber-800/60 dark:bg-amber-900/20 dark:text-amber-200" role="status" data-testid="assistant-temp-ended">
            {t('assistant.tempChatEnded')}
          </p>
        )}

        {state ? (
          <AssistantMessageList
            items={state.items}
            partial={state.partial}
            turnInFlight={turnInFlight}
            tools={state.tools}
            approvalWaits={waitsForApproval(state)}
            answering={answer.isPending}
            onAnswer={(approvalId, allow, forChat) => void doAnswer(approvalId, allow, forChat)}
            onRetry={lastUser?.text && !turnInFlight && conversationId !== null ? () => void doSend(lastUser.text, lastUser.tags) : null}
            onLoadOlder={state.olderCursor ? () => void loadOlder() : null}
            olderStatus={olderStatus}
            sentCount={sentCount}
            webUrl={status.data?.web_url}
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
        ) : loadError && !gone ? (
          <p className="flex-1 px-4 py-6 text-sm text-red-600 dark:text-red-400">{getLocalizedError(loadError, t, 'assistant.loadFailed')}</p>
        ) : (
          <div className="flex flex-1 items-center justify-center" data-testid="assistant-loading">
            <Spinner />
          </div>
        )}

        <footer className="space-y-2 border-t border-gray-200 px-4 py-3 dark:border-gray-700">
          {actionError && <p className="text-xs text-red-600 dark:text-red-400" role="alert">{actionError}</p>}
          <AssistantInput
            boxRef={boxRef}
            {...box}
            disabled={!state}
            onSend={doSend}
            notice={waits.notice}
            error={sendError}
            onEdit={() => setSendError(null)}
            skills={skills}
            tagContext={NO_TAG_CONTEXT}
          />
        </footer>
      </div>
    </Modal>
  )
}
