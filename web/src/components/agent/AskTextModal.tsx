import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Modal } from '@/components/ui/Modal'
import { Button } from '@/components/ui/Button'
import { MAX_MESSAGE_BYTES, utf8Length } from '@/utils/loomAsks'
import { ERROR_TEXT, TEXT_INPUT } from '@/components/ui/styles'

interface AskTextModalProps {
  title: string
  body: string
  fieldLabel: string
  action: string
  destructive?: boolean
  busy: boolean
  error: string
  onClose: () => void
  onConfirm: (text: string) => void
}

/** A confirmation that takes an optional text (loom's confirm sheet with a field). */
export function AskTextModal({ title, body, fieldLabel, action, destructive, busy, error, onClose, onConfirm }: AskTextModalProps): ReactElement {
  const { t } = useTranslation()
  const [text, setText] = useState('')
  const over = utf8Length(text.trim()) > MAX_MESSAGE_BYTES
  return (
    <Modal open onClose={onClose} title={title}>
      <div className="space-y-3">
        <p className="text-sm text-gray-600 dark:text-gray-300">{body}</p>
        <textarea rows={3} aria-label={fieldLabel} placeholder={fieldLabel} value={text} onChange={(e) => setText(e.target.value)} className={TEXT_INPUT} />
        {over && <p role="alert" className={`text-xs ${ERROR_TEXT}`}>{t('agent.reply.tooLong')}</p>}
        {error && <p className={`text-sm ${ERROR_TEXT}`}>{error}</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="button" variant={destructive ? 'danger' : 'primary'} disabled={busy || over} onClick={() => onConfirm(text.trim())}>
            {action}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
