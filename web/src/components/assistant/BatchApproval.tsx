import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import {
  textLength,
  textStart,
  type ApprovalBatch,
  type BatchField,
  type BatchMark,
  type BatchRow,
  type BatchTone,
} from '@/utils/approvalBatch'

// Rows past this many wait behind a "show all" button, so a 200-target call
// keeps the approval buttons near the top of the card.
const ROW_LIMIT = 20

const PRE_CLASS =
  'mt-1 whitespace-pre-wrap break-words rounded-md border border-amber-200 bg-white p-2 font-mono text-xs text-gray-900 dark:border-amber-700/50 dark:bg-gray-900 dark:text-gray-100'

const TONE_CLASS: Record<BatchTone, string> = {
  add: 'border-green-500 dark:border-green-400',
  change: 'border-indigo-400 dark:border-indigo-400',
  remove: 'border-red-500 dark:border-red-400',
}

const MARK_CLASS: Partial<Record<BatchMark, string>> = {
  new: 'bg-green-100 text-green-800 dark:bg-green-900/50 dark:text-green-300',
  change: 'bg-indigo-100 text-indigo-800 dark:bg-indigo-900/50 dark:text-indigo-300',
  edit: 'bg-indigo-100 text-indigo-800 dark:bg-indigo-900/50 dark:text-indigo-300',
  split: 'bg-indigo-100 text-indigo-800 dark:bg-indigo-900/50 dark:text-indigo-300',
  remove: 'bg-red-100 text-red-800 dark:bg-red-900/50 dark:text-red-300',
  delete: 'bg-red-100 text-red-800 dark:bg-red-900/50 dark:text-red-300',
  internal: 'bg-amber-100 text-amber-900 dark:bg-amber-900/50 dark:text-amber-200',
}
const MARK_DEFAULT = 'bg-gray-100 text-gray-700 dark:bg-gray-800 dark:text-gray-300'

function FieldLine({ field }: { field: BatchField }): ReactElement {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const v = field.value
  return (
    <div className="text-xs text-gray-700 dark:text-gray-300 break-words">
      <span className="font-mono text-gray-500 dark:text-gray-400">{field.name}: </span>
      {v.kind === 'text' && <span>{v.text}</span>}
      {v.kind === 'cleared' && <span className="italic text-gray-500 dark:text-gray-400">{t('assistant.batch.cleared')}</span>}
      {v.kind === 'long' && (
        <>
          {!open && <span>{textStart(v.text)} </span>}
          <span className="text-gray-500 dark:text-gray-400">· {t('assistant.batch.length', { n: textLength(v.text) })} · </span>
          <button
            type="button"
            onClick={() => setOpen((o) => !o)}
            className="font-medium text-indigo-700 hover:underline dark:text-indigo-300"
          >
            {open ? t('common.showLess') : t('assistant.batch.showFull')}
          </button>
          {open && <pre className={PRE_CLASS}>{v.text}</pre>}
        </>
      )}
    </div>
  )
}

function RowView({ row }: { row: BatchRow }): ReactElement {
  const { t } = useTranslation()
  return (
    <li className={`border-l-2 pl-2 ${TONE_CLASS[row.tone]}`} data-testid="assistant-batch-row">
      <div className="break-words text-xs">
        {row.marks.map((m) => (
          <span key={m} className={`mr-1 inline-block rounded px-1 text-[11px] font-medium leading-4 ${MARK_CLASS[m] ?? MARK_DEFAULT}`}>
            {t(`assistant.batch.mark.${m}`)}
          </span>
        ))}
        <span className="font-mono font-medium text-gray-900 dark:text-gray-100">{row.target}</span>
      </div>
      {row.fields.length > 0 && (
        <div className="mt-0.5 space-y-0.5">
          {row.fields.map((f, i) => (
            <FieldLine key={`${f.name}-${i}`} field={f} />
          ))}
        </div>
      )}
    </li>
  )
}

/**
 * The rows of a pending write or delete, under the card's summary line: one
 * per target, with what it changes, so a batch is read before it is approved.
 * It renders from the tool input alone.
 */
export function BatchApproval({ batch }: { batch: ApprovalBatch }): ReactElement {
  const { t } = useTranslation()
  const [all, setAll] = useState(false)
  const rows = all ? batch.rows : batch.rows.slice(0, ROW_LIMIT)
  return (
    <div className="mt-1.5 space-y-1" data-testid="assistant-batch">
      {batch.head.map((f) => (
        <FieldLine key={f.name} field={f} />
      ))}
      <ul className="space-y-1.5" aria-label={t('assistant.batch.listLabel')}>
        {rows.map((row, i) => (
          <RowView key={i} row={row} />
        ))}
      </ul>
      {batch.rows.length > ROW_LIMIT && (
        <button
          type="button"
          onClick={() => setAll((v) => !v)}
          className="text-xs font-medium text-indigo-700 hover:underline dark:text-indigo-300"
        >
          {all ? t('common.showLess') : t('assistant.batch.showAllRows', { n: batch.rows.length })}
        </button>
      )}
      {batch.note === 'workflow_delete' && (
        <p className="text-xs text-red-700 dark:text-red-300">{t('assistant.batch.workflowDeleteNote')}</p>
      )}
    </div>
  )
}
