import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { KeyboardEvent, ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { SendHorizontal } from 'lucide-react'
import type { AssistantSkillsInEffect } from '@/api/assistantSkillTypes'
import { applySkillPick, pickerEntries, pickerQuery, type PickerEntry } from '@/utils/assistantSkills'
import type { AssistantPrefill } from '@/contexts/assistantPanelContext'
import { SkillPicker } from './SkillPicker'

interface AssistantInputProps {
  /** A turn is running: the input waits for it. */
  busy: boolean
  /** The assistant cannot take messages (not signed in, unreachable). */
  disabled: boolean
  /** Resolves true once the message was accepted; the box keeps its text on false. */
  onSend: (text: string) => Promise<boolean>
  /** Why the last send failed, shown under the box. */
  error: string | null
  /** The text changed: the panel drops the error. */
  onEdit: () => void
  /** The skills the `/` picker offers; undefined while they load. */
  skills: AssistantSkillsInEffect | undefined
  /** A request to put in the box (it replaces the text and is never sent); applied once per seq. */
  prefill?: AssistantPrefill | null
  /** The prefill is in the box: the panel drops it. */
  onPrefillApplied?: (seq: number) => void
}

/** The message box: Enter sends, Shift+Enter starts a new line, `/` at the start opens the skill picker. */
export function AssistantInput({ busy, disabled, onSend, error, onEdit, skills, prefill, onPrefillApplied }: AssistantInputProps): ReactElement {
  const { t } = useTranslation()
  const [text, setText] = useState('')
  const [caret, setCaret] = useState(0)
  const [active, setActive] = useState(0)
  // Escape closes the picker until the text changes again.
  const [dismissed, setDismissed] = useState(false)
  const field = useRef<HTMLTextAreaElement | null>(null)
  const pickerBox = useRef<HTMLDivElement | null>(null)
  const pendingCaret = useRef<number | null>(null)
  const sending = useRef(false)
  const blocked = busy || disabled
  const appliedSeq = useRef<number | null>(null)
  // Bumped by each prefill so the focus effect runs even when the text did not change.
  const [focusRequest, setFocusRequest] = useState(0)
  const focusPending = useRef(false)
  // What had focus when the prefill arrived: a box that was blocked then only
  // takes focus later if the admin has not moved on in the meantime.
  const focusFrom = useRef<Element | null>(null)

  const query = pickerQuery(text, caret)
  const open = !blocked && !dismissed && query !== null
  // Shared before personal, so the arrow keys walk the rows in the order the picker draws them.
  const entries = useMemo<PickerEntry[]>(() => {
    if (query === null) return []
    const all = pickerEntries(skills ?? { shared: [], personal: [] }, query)
    return [...all.filter((e) => e.group === 'shared'), ...all.filter((e) => e.group === 'personal')]
  }, [skills, query])
  // A press anywhere but the box and the picker closes the picker. A row's own
  // press is inside the picker, so a pick still lands.
  useEffect(() => {
    if (!open) return
    const close = (e: MouseEvent) => {
      const target = e.target as Node | null
      if (target && (field.current?.contains(target) || pickerBox.current?.contains(target))) return
      setDismissed(true)
    }
    document.addEventListener('mousedown', close)
    return () => document.removeEventListener('mousedown', close)
  }, [open])
  const activeRow = Math.min(active, Math.max(entries.length - 1, 0))

  // A pick moves the caret after the inserted command once the new text is in the box.
  useLayoutEffect(() => {
    if (pendingCaret.current === null || !field.current) return
    field.current.setSelectionRange(pendingCaret.current, pendingCaret.current)
    pendingCaret.current = null
  }, [text])

  // The box may mount together with the prefill (the panel was closed), and
  // nothing restores an older draft over it. The caret goes to the end; the
  // text has no space-free `/token` at the caret, so the skill picker stays shut.
  useEffect(() => {
    if (!prefill || appliedSeq.current === prefill.seq) return
    appliedSeq.current = prefill.seq
    setText(prefill.text)
    setCaret(prefill.text.length)
    setActive(0)
    setDismissed(false)
    focusPending.current = true
    focusFrom.current = document.activeElement
    setFocusRequest((n) => n + 1)
    onEdit()
    onPrefillApplied?.(prefill.seq)
  }, [prefill, onEdit, onPrefillApplied])

  // A disabled box cannot take focus: wait until the assistant can take messages,
  // and drop the request if focus went elsewhere (say a form's modal) meanwhile.
  useEffect(() => {
    if (!focusPending.current || blocked || !field.current) return
    focusPending.current = false
    const now = document.activeElement
    const unmoved =
      now === null ||
      now === document.body ||
      now === focusFrom.current ||
      !!field.current.closest('aside')?.contains(now)
    if (!unmoved) return
    field.current.focus()
    const end = field.current.value.length
    field.current.setSelectionRange(end, end)
  }, [blocked, focusRequest])

  const submit = async () => {
    const raw = text
    const trimmed = raw.trim()
    if (!trimmed || blocked || sending.current) return
    sending.current = true
    try {
      if (await onSend(trimmed)) {
        // Text typed while the send was running stays.
        setText((cur) => (cur === raw ? '' : cur))
        setCaret(0)
      }
    } finally {
      sending.current = false
    }
  }

  const pick = (entry: PickerEntry) => {
    const next = applySkillPick(text, entry.command)
    pendingCaret.current = next.caret
    setText(next.text)
    setCaret(next.caret)
    setActive(0)
    onEdit()
  }

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.nativeEvent.isComposing) return
    if (open) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        if (entries.length === 0) return
        e.preventDefault()
        const step = e.key === 'ArrowDown' ? 1 : -1
        setActive((activeRow + step + entries.length) % entries.length)
        return
      }
      // With nothing to pick, Enter sends as usual: the server names an unknown skill.
      const picks = (e.key === 'Enter' || e.key === 'Tab') && !e.shiftKey
      if (picks && entries.length > 0) {
        e.preventDefault()
        pick(entries[activeRow])
        return
      }
      if (e.key === 'Escape') {
        e.preventDefault()
        // A <Modal> around the input (the temp chat) closes on a document-level
        // Escape; this one is the picker's alone.
        e.stopPropagation()
        setDismissed(true)
        return
      }
    }
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault()
      void submit()
    }
  }

  return (
    <div className="space-y-1">
      <div className="relative flex items-end gap-2">
        {open && (
          <div ref={pickerBox} className="contents">
            <SkillPicker entries={entries} active={activeRow} onPick={pick} />
          </div>
        )}
        <textarea
          ref={field}
          value={text}
          onChange={(e) => {
            setText(e.target.value)
            setCaret(e.target.selectionStart)
            setActive(0)
            setDismissed(false)
            onEdit()
          }}
          onSelect={(e) => setCaret(e.currentTarget.selectionStart)}
          onKeyDown={onKeyDown}
          disabled={blocked}
          rows={2}
          placeholder={busy ? t('assistant.thinking') : t('assistant.placeholder')}
          aria-label={t('assistant.placeholder')}
          aria-invalid={error ? true : undefined}
          className="max-h-40 min-h-[2.75rem] flex-1 resize-y rounded-md border border-gray-300 bg-white px-3 py-2 text-sm text-gray-900 placeholder:text-gray-400 focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500 disabled:opacity-60 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100"
          data-testid="assistant-input"
        />
        <button
          type="button"
          onClick={() => void submit()}
          disabled={blocked || !text.trim()}
          aria-label={t('assistant.send')}
          className="rounded-md bg-indigo-600 p-2 text-white hover:bg-indigo-700 disabled:opacity-50"
        >
          <SendHorizontal className="h-4 w-4" />
        </button>
      </div>
      {error && (
        <p className="text-xs text-red-600 dark:text-red-400" role="alert" data-testid="assistant-input-error">
          {error}
        </p>
      )}
    </div>
  )
}
