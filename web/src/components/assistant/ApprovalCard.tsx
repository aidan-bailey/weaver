import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { ShieldQuestion } from 'lucide-react'
import type { TranscriptItem } from '@/utils/assistantTranscript'
import { parseApprovalBatch } from '@/utils/approvalBatch'
import { autoRefusalReason, stringParams } from '@/utils/autoApproval'
import { parseTransitionActionsSave } from '@/utils/transitionActionApproval'
import { dropsOf, parseWorkflowSave } from '@/utils/workflowApproval'
import { BatchApproval } from './BatchApproval'
import { TransitionActionApproval } from './TransitionActionApproval'
import { WorkflowApproval, WorkflowDrops } from './WorkflowApproval'

interface ApprovalCardProps {
  item: TranscriptItem
  busy: boolean
  onAnswer: (allow: boolean, forChat: boolean) => void
}

// An answered approval as one line: the change's summary, then its outcome. A
// wrapping line (the auto outcome, whose refusal reason is long) breaks across
// rows; the other keeps one row and truncates the summary.
function ResolvedLine({
  summary,
  text,
  tone,
  wrap = false,
  testId,
}: {
  summary: string | undefined
  text: string
  tone: string
  wrap?: boolean
  testId?: string
}): ReactElement {
  const summaryText = (
    <span className={`${wrap ? '' : 'truncate '}font-mono text-gray-500 dark:text-gray-400`}>{summary}</span>
  )
  const outcome = (
    <span className={`${wrap ? '' : 'shrink-0 '}font-medium ${tone}`} data-testid={testId}>
      {wrap ? ' · ' : '· '}
      {text}
    </span>
  )
  return (
    <div className={`flex ${wrap ? 'items-start' : 'items-center'} gap-1.5 text-xs`} data-testid="assistant-approval-resolved">
      <ShieldQuestion className={`${wrap ? 'mt-0.5 ' : ''}h-3.5 w-3.5 shrink-0 text-gray-400`} aria-hidden />
      {wrap ? (
        <span className="min-w-0 break-words">
          {summaryText}
          {outcome}
        </span>
      ) : (
        <>
          {summaryText}
          {outcome}
        </>
      )}
    </div>
  )
}

/** A change waiting for the user's approval, collapsed to its outcome once answered. */
export function ApprovalCard({ item, busy, onAnswer }: ApprovalCardProps): ReactElement {
  const { t } = useTranslation()
  if (item.auto) {
    // Decided by the run's rule: a line, never buttons. An unknown reason shows the outcome alone, and so does
    // an approval that timed out or was cancelled.
    const refused = item.outcome !== 'allowed'
    const reason = autoRefusalReason(item.outcome, item.reason)
    const text = refused
      ? reason
        ? t('assistant.autoApproval.refused', { reason: t(`assistant.autoApproval.reasons.${reason}`, stringParams(item.reasonParams)) })
        : t(`assistant.outcome.${item.outcome || 'denied'}`)
      : t('assistant.autoApproval.allowed')
    const tone = refused ? 'text-gray-500 dark:text-gray-400' : 'text-green-700 dark:text-green-400'
    return <ResolvedLine summary={item.summary || item.tool} text={text} tone={tone} wrap testId="assistant-approval-auto" />
  }
  if (!item.pending) {
    const outcome = item.outcome || 'cancelled'
    const tone = outcome === 'allowed' ? 'text-green-700 dark:text-green-400' : 'text-gray-500 dark:text-gray-400'
    return <ResolvedLine summary={item.summary || item.tool} text={t(`assistant.outcome.${outcome}`)} tone={tone} />
  }
  // An input the cards do not recognise, or none (the runner drops one past
  // 128 KiB), leaves the summary line alone, but for the actions a
  // save_workflow call deletes, which the card names whatever the rest holds.
  const save = parseTransitionActionsSave(item.tool ?? '', item.input)
  const workflow = save ? null : parseWorkflowSave(item.tool ?? '', item.input)
  const batch = save || workflow ? null : parseApprovalBatch(item.tool ?? '', item.input)
  const drops = save || workflow ? [] : dropsOf(item.tool ?? '', item.input)
  return (
    <div
      className="rounded-lg border border-amber-300 bg-amber-50 p-3 dark:border-amber-700/60 dark:bg-amber-900/20"
      data-testid="assistant-approval"
    >
      {save ? (
        <TransitionActionApproval save={save} />
      ) : workflow ? (
        <WorkflowApproval save={workflow} />
      ) : (
        <>
          <p className="font-mono text-sm text-gray-900 dark:text-gray-100 break-words">{item.summary || item.tool}</p>
          {batch && <BatchApproval batch={batch} />}
          {drops.length > 0 && <WorkflowDrops drops={drops} />}
        </>
      )}
      <div className="mt-2 flex flex-wrap gap-2">
        <button
          type="button"
          disabled={busy}
          onClick={() => onAnswer(true, false)}
          className="rounded-md bg-indigo-600 px-3 py-1 text-xs font-medium text-white hover:bg-indigo-700 disabled:opacity-50"
        >
          {t('assistant.approve')}
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={() => onAnswer(false, false)}
          className="rounded-md border border-gray-300 px-3 py-1 text-xs font-medium text-gray-700 hover:bg-gray-100 disabled:opacity-50 dark:border-gray-600 dark:text-gray-300 dark:hover:bg-gray-800"
        >
          {t('assistant.deny')}
        </button>
        <button
          type="button"
          disabled={busy}
          onClick={() => onAnswer(true, true)}
          className="rounded-md px-2 py-1 text-xs font-medium text-indigo-700 hover:bg-indigo-100 disabled:opacity-50 dark:text-indigo-300 dark:hover:bg-indigo-900/40"
        >
          {t('assistant.approveAll')}
        </button>
      </div>
    </div>
  )
}
