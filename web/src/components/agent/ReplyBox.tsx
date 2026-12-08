// Ported from loom internal/web/ui/src/conversation/ReplyBox.tsx @ e68262ec.
import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { Session } from '@/api/loomTypes'
import { Button } from '@/components/ui/Button'
import { useSendAgentReply } from '@/hooks/useAgentSession'
import { canReply } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import { MAX_MESSAGE_BYTES, utf8Length } from '@/utils/loomAsks'
import { ERROR_TEXT, MUTED, TEXT_INPUT } from './styles'

interface ReplyBoxProps {
  projectKey: string
  itemNumber: number
  namespace?: string
  session: Session
  /** A draft to start from, and a callback that keeps it (the dock stores it so a switch of item loses nothing). */
  initialText?: string
  onTextChange?: (text: string) => void
}

/** ReplyBox sends a reply to the session; Ctrl/Cmd+Enter sends too. */
export function ReplyBox({ projectKey, itemNumber, namespace, session, initialText, onTextChange }: ReplyBoxProps): ReactElement | null {
  const { t } = useTranslation()
  const [text, setText] = useState(initialText ?? '')
  const [error, setError] = useState('')
  const send = useSendAgentReply(projectKey, itemNumber, namespace)
  if (!canReply(session)) {
    return session.group === 'paused' ? <p className={`text-xs ${MUTED}`}>{t('agent.reply.paused')}</p> : null
  }
  const reply = text.trim()
  const over = utf8Length(reply) > MAX_MESSAGE_BYTES
  const disabled = reply === '' || over || send.isPending
  function change(next: string) {
    setText(next)
    onTextChange?.(next)
  }
  async function submit() {
    if (disabled) return
    setError('')
    try {
      await send.mutateAsync(reply)
    } catch (err) {
      setError(getLocalizedError(err, t, 'agent.reply.failed'))
      return
    }
    // The box may have unmounted mid-send: the stored draft still clears.
    setText('')
    onTextChange?.('')
  }
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-end gap-2">
        <textarea
          rows={2}
          aria-label={t('agent.reply.label')}
          placeholder={t('agent.reply.placeholder')}
          value={text}
          onChange={(e) => change(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
              e.preventDefault()
              void submit()
            }
          }}
          className={TEXT_INPUT}
        />
        <Button disabled={disabled} onClick={() => void submit()}>{t('agent.reply.send')}</Button>
      </div>
      {over && <p role="alert" className={`text-xs ${ERROR_TEXT}`}>{t('agent.reply.tooLong')}</p>}
      {error && <p className={`text-sm ${ERROR_TEXT}`}>{error}</p>}
    </div>
  )
}
