import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { MyAgentSession } from '@/api/agentSessions'
import { AgentStatusBadge } from '@/components/agent/AgentStatusBadge'
import { NeedsYouAnswer } from '@/components/agent/NeedsYouAnswer'
import { AGENT_DOT } from '@/components/agent/styles'
import { Button } from '@/components/ui/Button'
import { useAgentSession } from '@/hooks/useAgentSession'
import { useDockActions, useDockFrame } from '@/hooks/useDock'
import { AGENT_POLL_OPEN_MS } from '@/utils/agentSession'
import { MEANING_COLOR, sessionMeaning } from '@/utils/agentStatus'
import { pinFoldedLabelKey, pinQuestion } from '@/utils/dock'
import { stillWaiting } from '@/utils/needsYou'

interface DockPinProps {
  /** The shown item's agent row, waiting on the user (`pinShown`). */
  row: MyAgentSession
  /** The namespace its requests pass (`paneNamespace`), so it shares the agent view's cache entries. */
  namespace: string | undefined
}

/**
 * The agent's waiting question, pinned at the top of the dock's assistant view (design: "The pin"):
 * what the Inbox's entry shows for the agent, under its status and Fold, or folded to one line. Its
 * reply box keeps the dock's draft for the session, which the agent view shares. Mount it only while
 * the assistant view shows, keyed by session, so its box always starts from the latest draft.
 */
export function DockPin({ row, namespace }: DockPinProps): ReactElement | null {
  const { t } = useTranslation()
  const { pinFolded } = useDockFrame()
  const { setPinFolded, getDraft, saveDraft } = useDockActions()
  const { data: view, isError: readFailed } = useAgentSession(row.project_key, row.item_number, {
    enabled: true,
    tabOpen: true,
    namespace,
    // Poll even before a first read lands, so a pin whose first read failed recovers, as an Inbox entry does.
    refetchMs: AGENT_POLL_OPEN_MS,
  })
  if (!stillWaiting(view)) return null

  const session = view?.session ?? row
  const draftId = view?.session?.id ?? row.id

  return (
    <section
      aria-label={t('dock.pin.label')}
      data-testid="dock-pin"
      className="max-h-[40dvh] shrink-0 overflow-y-auto overscroll-contain border-b border-gray-200 px-4 py-3 dark:border-gray-700"
    >
      {pinFolded ? (
        <div className="flex items-center gap-2 text-sm">
          <span aria-hidden className={`h-2 w-2 shrink-0 rounded-full ${AGENT_DOT[MEANING_COLOR[sessionMeaning(session)]]}`} />
          <span className="shrink-0 font-medium text-gray-900 dark:text-gray-100">{t(pinFoldedLabelKey(session))}</span>
          <span className="min-w-0 flex-1 truncate text-gray-700 dark:text-gray-300">{pinQuestion(row, view?.loom ?? null)}</span>
          <Button variant="ghost" size="sm" aria-expanded={false} onClick={() => setPinFolded(false)}>
            {t('dock.pin.show')}
          </Button>
        </div>
      ) : (
        <div className="flex flex-col gap-3">
          <div className="flex items-center gap-2">
            <span className="text-xs font-semibold text-gray-900 dark:text-gray-100">{t('dock.pin.agent')}</span>
            <AgentStatusBadge session={session} />
            <Button variant="ghost" size="sm" className="ml-auto" aria-expanded onClick={() => setPinFolded(true)}>
              {t('dock.pin.fold')}
            </Button>
          </div>
          <NeedsYouAnswer
            row={row}
            view={view}
            readFailed={readFailed}
            namespace={namespace}
            replyDraft={{ initialText: getDraft(draftId), onTextChange: (text) => saveDraft(draftId, text) }}
          />
        </div>
      )}
    </section>
  )
}
