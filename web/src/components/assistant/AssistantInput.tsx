import { useState } from 'react'
import type { KeyboardEvent, ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { SendHorizontal } from 'lucide-react'

interface AssistantInputProps {
  /** A turn is running: the input waits for it. */
  busy: boolean
  /** The assistant cannot take messages (not signed in, unreachable). */
  disabled: boolean
  onSend: (text: string) => void
}

/** The message box: Enter sends, Shift+Enter starts a new line. */
export function AssistantInput({ busy, disabled, onSend }: AssistantInputProps): ReactElement {
  const { t } = useTranslation()
  const [text, setText] = useState('')
  const blocked = busy || disabled

  const submit = () => {
    const trimmed = text.trim()
    if (!trimmed || blocked) return
    onSend(trimmed)
    setText('')
  }

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault()
      submit()
    }
  }

  return (
    <div className="flex items-end gap-2">
      <textarea
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={onKeyDown}
        disabled={blocked}
        rows={2}
        placeholder={busy ? t('assistant.thinking') : t('assistant.placeholder')}
        aria-label={t('assistant.placeholder')}
        className="max-h-40 min-h-[2.75rem] flex-1 resize-y rounded-md border border-gray-300 bg-white px-3 py-2 text-sm text-gray-900 placeholder:text-gray-400 focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500 disabled:opacity-60 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100"
        data-testid="assistant-input"
      />
      <button
        type="button"
        onClick={submit}
        disabled={blocked || !text.trim()}
        aria-label={t('assistant.send')}
        className="rounded-md bg-indigo-600 p-2 text-white hover:bg-indigo-700 disabled:opacity-50"
      >
        <SendHorizontal className="h-4 w-4" />
      </button>
    </div>
  )
}
