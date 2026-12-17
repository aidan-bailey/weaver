import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { ERROR_TEXT, MUTED } from '@/components/agent/styles'
import { SkipWrapUpOption } from '@/components/agent/SkipWrapUpOption'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { useCloseAgents } from '@/hooks/useAgentSession'
import { useDockActions } from '@/hooks/useDock'
import { getLocalizedError } from '@/utils/apiError'
import type { AssistantItemRef } from '@/api/assistantTypes'

interface CloseItemModalProps {
  item: AssistantItemRef
  displayId: string
  /** The item's open chats as the list showed them when the dialog opened. */
  chatIds: string[]
  /** The item's agent has finished, so closing it is ticked from the start; a working agent is only closed by a tick the user makes. */
  finished: boolean
  onClose: () => void
}

/** One request's outcome, so a refusal is data and the next part still runs. */
function settle(p: Promise<unknown>): Promise<PromiseSettledResult<unknown>> {
  return Promise.allSettled([p]).then(([r]) => r)
}

/**
 * One dialog for an item's chats and its agent session, from its row in the dock's list. A tick per kind: the
 * ticked ones close in turn (the chats, then the agent), and a part that succeeded leaves the dialog while one that failed stays, ticked, with
 * its error under it, for Confirm to try again. The owner (`Dock`) hands it a snapshot of the row: the close's
 * refetch re-renders the row and takes it out of the list, and this dialog, with what it has left to do, outlives
 * both.
 */
export function CloseItemModal({ item, displayId, chatIds, finished, onClose }: CloseItemModalProps): ReactElement {
  const { t } = useTranslation()
  const { closeChats } = useDockActions()
  const closeAgents = useCloseAgents()
  const [chatsLeft, setChatsLeft] = useState(chatIds.length > 0)
  const [agentLeft, setAgentLeft] = useState(true)
  const [chatsTicked, setChatsTicked] = useState(true)
  const [agentTicked, setAgentTicked] = useState(finished)
  const [skipWrapUp, setSkipWrapUp] = useState(false)
  const [chatsError, setChatsError] = useState('')
  const [agentError, setAgentError] = useState('')
  const [running, setRunning] = useState(false)

  const closeChatsNow = chatsLeft && chatsTicked
  const closeAgentNow = agentLeft && agentTicked

  async function confirm() {
    setRunning(true)
    setChatsError('')
    setAgentError('')
    // The chats first, to their end, then the agent: closing the shown item's chat moves the dock to the item's agent
    // view, and the agent's close keeps its ask only if the dock is already there when it answers. A chats failure
    // does not stop the agent's close: each part reports its own.
    const chats = await settle(closeChatsNow ? closeChats(chatIds) : Promise.resolve())
    const agent = await settle(
      closeAgentNow
        ? closeAgents({ projectKey: item.project_key, itemNumber: item.number, namespace: item.namespace }, { skipWrapUp })
        : Promise.resolve(),
    )
    setRunning(false)
    if (chats.status === 'rejected') setChatsError(getLocalizedError(chats.reason, t, 'assistant.loadFailed'))
    else if (closeChatsNow) setChatsLeft(false)
    if (agent.status === 'rejected') setAgentError(getLocalizedError(agent.reason, t, 'agent.close.requestFailed'))
    else if (closeAgentNow) setAgentLeft(false)
    if (chats.status === 'fulfilled' && agent.status === 'fulfilled') onClose()
  }

  return (
    <Modal open onClose={onClose} title={t('dock.closeItem.title', { item: displayId })}>
      <div className="space-y-4">
        {chatsLeft && (
          <div className="space-y-1">
            <label className="flex items-center gap-2 text-sm text-gray-900 dark:text-gray-100">
              <input
                type="checkbox"
                checked={chatsTicked}
                disabled={running}
                onChange={(e) => setChatsTicked(e.target.checked)}
                className="h-4 w-4 rounded border-gray-300 text-indigo-600 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800"
              />
              {t('dock.closeItem.chats', { count: chatIds.length })}
            </label>
            <p className={`pl-6 text-xs ${MUTED}`}>{t('dock.closeItem.chatsHint')}</p>
            {chatsError && <p className={`pl-6 text-sm ${ERROR_TEXT}`}>{chatsError}</p>}
          </div>
        )}
        {agentLeft && (
          <div className="space-y-2">
            <label className="flex items-center gap-2 text-sm text-gray-900 dark:text-gray-100">
              <input
                type="checkbox"
                checked={agentTicked}
                disabled={running}
                onChange={(e) => setAgentTicked(e.target.checked)}
                className="h-4 w-4 rounded border-gray-300 text-indigo-600 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800"
              />
              {t('dock.closeItem.agent')}
            </label>
            <p className={`pl-6 text-sm ${MUTED}`}>{t('agent.close.body')}</p>
            <div className="pl-6">
              <SkipWrapUpOption checked={skipWrapUp} onChange={setSkipWrapUp} disabled={running || !agentTicked} />
            </div>
            {agentError && <p className={`pl-6 text-sm ${ERROR_TEXT}`}>{agentError}</p>}
          </div>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="button" variant="danger" disabled={running || (!closeChatsNow && !closeAgentNow)} onClick={() => void confirm()}>
            {t('dock.closeItem.confirm')}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
