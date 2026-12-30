import { useId, useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { PickChips } from '@/components/assistant/PickChips'
import { Button } from '@/components/ui/Button'
import { BORDER, ERROR_TEXT, MUTED } from '@/components/ui/styles'
import { Tooltip } from '@/components/ui/Tooltip'
import { getLocalizedError } from '@/utils/apiError'
import { FOLD_LINES } from '@/utils/messageLines'
import { CHAT_SEND_MODES } from '@/utils/sendMode'
import type { WaitingRow } from '@/utils/waitingRow'
import { SentMessage, type MessageHome } from './SentMessage'

export interface WaitingRowActions {
  onRetry: (row: WaitingRow) => void
  onDismiss: (row: WaitingRow) => void
  onCancel?: (row: WaitingRow) => void
  onSendNow?: (row: WaitingRow) => void
  /** Puts the row's message back in the box, which takes the focus. */
  onEdit?: (row: WaitingRow) => void
  /** The box is empty: Edit is off while it is not. */
  canEdit?: boolean
}

interface WaitingRowsProps {
  rows: WaitingRow[]
  /** Absent where the reader can't answer: the rows then have no buttons. */
  actions?: WaitingRowActions
  /** A turn is running. */
  working: boolean
  disabled?: boolean
  /** The key of the row an action is out for: no other starts until it settles. */
  acting?: string | null
  /** The i18n key shown for a failed send whose error says nothing. */
  errorFallback: string
  /** Where the files of the rows' messages live. */
  home?: MessageHome
  /** Gives the focus to the chat's box: a pressed button turns off, or goes with its row. */
  takeFocus: () => void
}

type RowProps = Pick<WaitingRowsProps, 'actions' | 'working' | 'disabled' | 'errorFallback' | 'home' | 'takeFocus'> & {
  row: WaitingRow
  /** An action is out. */
  busy: boolean
}

function Row({ row, actions, working, disabled, busy, errorFallback, home, takeFocus }: RowProps): ReactElement {
  const { t } = useTranslation()
  const textId = useId()
  const [open, setOpen] = useState(false)
  const lines = row.text.split('\n')
  const folded = lines.length > FOLD_LINES && !open
  const failed = row.kind === 'failed' || (row.kind === 'waiting' && row.why !== '')
  const waits = row.kind === 'waiting' && !failed
  // With no turn running there is nothing to cut, and a message loom no longer holds can't be cancelled. Neither is
  // offered while the message's own POST is out: a `now` one is about to cut the turn itself.
  const acts = waits && !row.pending
  const sendNow = acts && working ? actions?.onSendNow : undefined
  const cancel = acts && row.held ? actions?.onCancel : undefined
  const edit = row.edit ? actions?.onEdit : undefined
  const editBusy = !actions?.canEdit

  // Every row's buttons have the same names: the description says which message each is for.
  const press = (action: (row: WaitingRow) => void) => ({
    'aria-describedby': textId,
    onClick: () => {
      action(row)
      takeFocus()
    },
  })

  let status = ''
  if (row.kind === 'sending') status = t('chat.waiting.sending')
  else if (row.kind === 'failed') status = t('chat.waiting.notSent', { error: getLocalizedError(row.error, t, errorFallback) })
  else if (row.kind === 'command') status = t('chat.waiting.command')
  else if (row.kind === 'waiting') {
    // Loom holds a message whose mode it doesn't name until the turn ends.
    const mode = CHAT_SEND_MODES.find((m) => m === row.mode) ?? 'when_finished'
    if (failed) status = t('chat.waiting.failed', { why: row.why })
    else status = row.forApproval ? t('chat.waiting.forApproval') : t(`chat.send.mode.${mode}`)
  }

  return (
    <div data-testid="waiting-row" className={`flex flex-wrap items-start gap-x-3 gap-y-1 rounded-lg border ${BORDER} px-3 py-2`}>
      <div id={textId} className="min-w-48 flex-1">
        {row.parts ? (
          <SentMessage parts={row.parts} home={home} />
        ) : (
          <>
            {row.text !== '' && (
              <div className="text-sm break-words whitespace-pre-wrap text-gray-900 dark:text-gray-100">
                {folded ? lines.slice(0, FOLD_LINES).join('\n') : row.text}
              </div>
            )}
            {folded && (
              <button type="button" className={`text-xs ${MUTED} hover:underline`} onClick={() => setOpen(true)}>
                {t('agent.turns.moreLines', { n: lines.length - FOLD_LINES })}
              </button>
            )}
          </>
        )}
        {row.picks && (
          <div className={row.text === '' ? '' : 'mt-1'}>
            <PickChips picks={row.picks} waiting />
          </div>
        )}
      </div>
      {status !== '' && (
        <div className="ml-auto flex max-w-full flex-wrap items-center justify-end gap-2">
          {/* A new element once it fails: a screen reader announces an alert that appears. */}
          <span
            key={failed ? 'failed' : 'status'}
            role={failed ? 'alert' : undefined}
            className={`min-w-0 text-xs break-words ${failed ? ERROR_TEXT : MUTED}`}
          >
            {status}
          </span>
          {sendNow && (
            <Button variant="ghost" size="sm" disabled={disabled || busy} {...press(sendNow)}>
              {t('chat.waiting.sendNow')}
            </Button>
          )}
          {cancel && (
            <Button variant="ghost" size="sm" disabled={disabled || busy} {...press(cancel)}>
              {t('chat.waiting.cancel')}
            </Button>
          )}
          {failed && actions && (
            <>
              {row.retry !== null && (
                <Button variant="ghost" size="sm" disabled={disabled} {...press(actions.onRetry)}>
                  {t(row.retry === 'when_finished' ? 'chat.waiting.sendWhenFinished' : 'chat.waiting.retry')}
                </Button>
              )}
              {edit && (
                <Tooltip content={editBusy ? t('chat.waiting.editBusy') : undefined}>
                  {/* Not `disabled` while the box holds something, so the keyboard gets to it and to the reason. */}
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={disabled}
                    aria-disabled={editBusy || undefined}
                    aria-describedby={editBusy ? `${textId} ${textId}-busy` : textId}
                    className={editBusy ? 'cursor-not-allowed opacity-50' : ''}
                    onClick={() => {
                      if (!editBusy) edit(row)
                    }}
                  >
                    {t('chat.waiting.edit')}
                  </Button>
                  <span id={`${textId}-busy`} hidden>
                    {t('chat.waiting.editBusy')}
                  </span>
                </Tooltip>
              )}
              <Button variant="ghost" size="sm" disabled={disabled} {...press(actions.onDismiss)}>
                {t('chat.waiting.dismiss')}
              </Button>
            </>
          )}
        </div>
      )}
    </div>
  )
}

/** The messages a chat has sent that its transcript does not show yet, oldest first. */
export function WaitingRows({ rows, actions, working, disabled, acting = null, errorFallback, home, takeFocus }: WaitingRowsProps): ReactElement | null {
  if (rows.length === 0) return null
  return (
    <div data-testid="waiting-rows" className="space-y-2">
      {rows.map((row) => (
        <Row
          key={row.key}
          row={row}
          actions={actions}
          working={working}
          disabled={disabled}
          busy={acting !== null}
          errorFallback={errorFallback}
          home={home}
          takeFocus={takeFocus}
        />
      ))}
    </div>
  )
}
