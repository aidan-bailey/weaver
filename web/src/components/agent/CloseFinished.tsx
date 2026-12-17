import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { MyAgentSession } from '@/api/agentSessions'
import { ERROR_TEXT, MUTED } from '@/components/ui/styles'
import { CLOSE_FINISHED_TEXT_CLASS } from '@/components/agent/styles'
import { SkipWrapUpOption } from '@/components/agent/SkipWrapUpOption'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { useCloseAgents } from '@/hooks/useAgentSession'
import { spansNamespaces } from '@/utils/agentDock'
import { hasUnsavedWork } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'

/** The agent's identity in the dialog: its namespace, project and item number, as a row's key. */
const agentKey = (a: MyAgentSession) => `${a.namespace_slug}/${a.project_key}-${a.item_number}`

interface CloseFinishedModalProps {
  /** The finished agents as they were when the dialog opened: a close's refetch takes them out of every list, and this dialog outlives that. */
  agents: MyAgentSession[]
  onClose: () => void
}

/**
 * One dialog for closing several finished agents: a ticked row each (all ticked), the session-close text once, and one
 * "Skip the wrap-up" for all. Confirm sends one close per ticked row together and waits for all of them; a row that
 * succeeded leaves the list, one that failed stays ticked with its error under it for Confirm to try again, and with
 * none failed the dialog closes.
 */
export function CloseFinishedModal({ agents, onClose }: CloseFinishedModalProps): ReactElement {
  const { t } = useTranslation()
  const closeAgents = useCloseAgents()
  const [left, setLeft] = useState(agents)
  const [unticked, setUnticked] = useState<Set<string>>(() => new Set())
  const [errors, setErrors] = useState<Record<string, string>>({})
  const [skipWrapUp, setSkipWrapUp] = useState(false)
  const [running, setRunning] = useState(false)
  const labelled = spansNamespaces(agents)
  const ticked = left.filter((a) => !unticked.has(agentKey(a)))

  async function confirm() {
    setRunning(true)
    setErrors({})
    const batch = ticked
    // Every request goes out together and every one is waited for: one's refusal never stops the others.
    const results = await Promise.allSettled(
      batch.map((a) =>
        closeAgents({ projectKey: a.project_key, itemNumber: a.item_number, namespace: a.namespace_slug }, { skipWrapUp }),
      ),
    )
    setRunning(false)
    const failed: Record<string, string> = {}
    const done = new Set<string>()
    results.forEach((r, i) => {
      const key = agentKey(batch[i])
      if (r.status === 'fulfilled') done.add(key)
      else failed[key] = getLocalizedError(r.reason, t, 'agent.close.requestFailed')
    })
    if (Object.keys(failed).length === 0) {
      onClose()
      return
    }
    setLeft((rows) => rows.filter((a) => !done.has(agentKey(a))))
    setErrors(failed)
  }

  return (
    <Modal open onClose={onClose} title={t('agent.closeFinished.title', { count: left.length })}>
      <div className="space-y-4">
        <p className="text-sm text-gray-700 dark:text-gray-300">{t('agent.close.body')}</p>
        <ul className="max-h-[40dvh] space-y-2 overflow-y-auto overscroll-contain">
          {left.map((a) => {
            const key = agentKey(a)
            const displayId = `${a.project_key}-${a.item_number}`
            return (
              <li key={key} data-testid="close-finished-row" className="space-y-0.5">
                <label className="flex items-start gap-2 text-sm text-gray-900 dark:text-gray-100">
                  <input
                    type="checkbox"
                    checked={!unticked.has(key)}
                    disabled={running}
                    onChange={(e) =>
                      setUnticked((s) => {
                        const next = new Set(s)
                        if (e.target.checked) next.delete(key)
                        else next.add(key)
                        return next
                      })
                    }
                    className="mt-0.5 h-4 w-4 shrink-0 rounded border-gray-300 text-indigo-600 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800"
                  />
                  <span className="min-w-0 break-words">
                    <span className="font-mono font-medium">{displayId}</span> {a.item_title}
                    {labelled && <span className={`ml-2 text-xs ${MUTED}`}>{a.namespace_name}</span>}
                  </span>
                </label>
                {hasUnsavedWork(a) && (
                  <p data-testid="close-finished-unsaved" className="pl-6 text-xs text-amber-600 dark:text-amber-400">
                    {t('agent.closeFinished.unsaved')}
                  </p>
                )}
                {errors[key] && <p className={`pl-6 text-sm ${ERROR_TEXT}`}>{errors[key]}</p>}
              </li>
            )
          })}
        </ul>
        <SkipWrapUpOption checked={skipWrapUp} onChange={setSkipWrapUp} disabled={running} />
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="button" variant="danger" disabled={running || ticked.length === 0} onClick={() => void confirm()}>
            {t('agent.closeFinished.confirm', { count: ticked.length })}
          </Button>
        </div>
      </div>
    </Modal>
  )
}

interface CloseFinishedButtonProps {
  agents: MyAgentSession[]
  /** Replaces the text-button look (`CLOSE_FINISHED_TEXT_CLASS`), for a surface that wants another (`CLOSE_FINISHED_BUTTON_CLASS`, the tables' header). */
  className?: string
  /**
   * For a surface whose button sits where the list can empty (the rail's heading): the button only reports the agents,
   * and the surface owns the dialog above everything that can unmount.
   */
  onOpen?: (agents: MyAgentSession[]) => void
}

/**
 * "Close finished agents": shown while two or more agents are finished (with one, the row's own control is the same
 * clicks). Without `onOpen` it owns its dialog, which takes a snapshot of `agents` and stays open whatever `agents`
 * becomes, as long as the button itself stays mounted (a table's header does).
 */
export function CloseFinishedButton({ agents, className = CLOSE_FINISHED_TEXT_CLASS, onOpen }: CloseFinishedButtonProps): ReactElement {
  const { t } = useTranslation()
  const [snapshot, setSnapshot] = useState<MyAgentSession[] | null>(null)
  return (
    <>
      {agents.length >= 2 && (
        <button type="button" data-testid="close-finished" onClick={() => (onOpen ? onOpen(agents) : setSnapshot(agents))} className={className}>
          {t('agent.closeFinished.button')}
        </button>
      )}
      {snapshot && <CloseFinishedModal agents={snapshot} onClose={() => setSnapshot(null)} />}
    </>
  )
}
