import { useCallback, useEffect, useImperativeHandle, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { ClipboardEvent, DragEvent, FocusEvent, KeyboardEvent, ReactElement, ReactNode, Ref } from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'
import { SendHorizontal, Square } from 'lucide-react'
import type { AssistantStoredTag, AssistantTagResult } from '@/api/assistantTypes'
import { ERROR_TEXT, MUTED, TEXT_INPUT } from '@/components/ui/styles'
import { TagChips } from '@/components/assistant/TagChips'
import { TagPicker } from '@/components/assistant/TagPicker'
import { Button } from '@/components/ui/Button'
import type { AssistantPrefill } from '@/contexts/dockContext'
import { useTagSearch, type TagSource } from '@/hooks/useAssistantTags'
import { FINE_HOVER_MEDIA_QUERY } from '@/hooks/useMediaQuery'
import type { BoxRestore } from '@/hooks/useReplyDraft'
import { getLocalizedError } from '@/utils/apiError'
import { applySkillPick, pickerQuery } from '@/utils/assistantSkills'
import { addTagPick, applyTagPick, countedTags, orderTagResults, storedFromResult, tagKeyAction, tagQuery, tagResultsCurrent } from '@/utils/assistantTags'
import { EMPTY_DRAFT, type BoxDraft, type MessageDraft } from '@/utils/boxDraft'
import { utf8Length } from '@/utils/loomAsks'
import { commandHeld, firstRow, holdsBack, putBack, stepRow, takesFocusBack } from '@/utils/messageBox'
import { sendModeForKey, type ChatSendMode } from '@/utils/sendMode'
import { filesIn } from '@/utils/stagedFiles'
import { AttachButton, BoxFiles, type BoxAttach } from './BoxFiles'
import { CommandPicker, type CommandEntry } from './CommandPicker'
import { BeforeLock, MessageField, type MessageFieldHandle } from './MessageField'
import { SendMenu } from './SendMenu'

interface Look {
  box: string
  field: string
  error: string
  errorIsAlert: boolean
  send: 'icon' | 'button'
  /** The `@` picker is drawn outside the box, as the `/` one always is: the box may sit in a scroller (the dock's pin) that would clip it. */
  tagsFloat: boolean
  testIds?: { field: string; send: string; error: string }
}

// Each chat's styling and test ids, as they were before the chats shared this box. The assistant's test ids
// are E2E selectors; the agent chat's specs find the field and the button by their names.
const LOOKS = {
  assistant: {
    box: 'space-y-1',
    field:
      'max-h-40 min-h-[2.75rem] flex-1 resize-y rounded-md border border-gray-300 bg-white px-3 py-2 text-sm text-gray-900 placeholder:text-gray-400 focus:border-indigo-500 focus:outline-none focus:ring-1 focus:ring-indigo-500 disabled:opacity-60 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100',
    error: `text-xs ${ERROR_TEXT}`,
    errorIsAlert: true,
    send: 'icon',
    tagsFloat: false,
    testIds: { field: 'assistant-input', send: 'assistant-send', error: 'assistant-input-error' },
  },
  agent: {
    box: 'flex flex-col gap-2',
    // A disabled field may keep a drop to itself, and the browser then opens the file: the box around it gets the drop.
    field: `${TEXT_INPUT} disabled:pointer-events-none`,
    error: `text-sm ${ERROR_TEXT}`,
    errorIsAlert: false,
    send: 'button',
    tagsFloat: true,
  },
} satisfies Record<string, Look>

export type MessageBoxLook = keyof typeof LOOKS

/** What a chat asks of its message box. */
export interface MessageBoxHandle {
  /**
   * Takes the focus from a button that goes, or turns off, with its press, or it would be the page's. Not on a touch
   * device, where that raises the keyboard over the transcript.
   */
  takeFocus(): void
}

export interface MessageBoxProps {
  ref?: Ref<MessageBoxHandle>
  look: MessageBoxLook
  /** The field's accessible name. */
  label: string
  placeholder: string
  /** The send button's name. */
  sendLabel: string
  /** The box waits for something (a turn, in a chat that takes no message meanwhile) and takes no typing. */
  busy?: boolean
  /** The chat cannot take messages (not signed in, unreachable). */
  disabled?: boolean
  /**
   * Resolves true once the message was accepted; on false the box keeps its text (with `clearOnSend`, puts it back).
   * `tags` is empty without the tag picker, and `mode` is null without `sendMenu` and for a `plainCommand`.
   */
  onSend: (text: string, tags: AssistantStoredTag[], mode: ChatSendMode | null) => Promise<boolean>
  /** Offers the send modes in a menu beside Send; Send and Enter use `defaultMode`, Ctrl+Enter `now`. */
  sendMenu?: {
    modes: ChatSendMode[]
    defaultMode: ChatSendMode
    onDefaultChange: (mode: ChatSendMode) => void
    /** No turn runs, so every mode sends at once. */
    idle: boolean
  }
  /** Present while a turn runs: a Stop button, and Escape in the field does the same. */
  stop?: {
    onStop: () => void
    /** The stop is still out. */
    busy: boolean
  }
  /** Why the last send failed, shown under the box. */
  error?: string | null
  /** What the host has to say under the box (a stop that failed). Typing that must wait for a send still out shows there first. */
  notice?: string | null
  /** The text changed (typed, picked or prefilled). */
  onEdit?: () => void
  /** Offers the `/` command picker. */
  commandPicker?: {
    /** The entries for what is typed of a name, as they are drawn; undefined for no picker. The same function until they change. */
    entries: (query: string) => CommandEntry[] | undefined
    /** Matches a character a name may hold. */
    chars: RegExp
    /** The list's accessible name. */
    label: string
    /** What the picker says when nothing matches; without it, it shuts. */
    none?: string
    /** The text begins with `/`: a host that reads its commands only when asked reads them now. The same function on each render. */
    onOpen?: () => void
  }
  /** Offers the `@` tag picker, with what it searches. */
  tagPicker?: TagSource
  /** Whether a text is a command that goes without a mode, tags or files: the `@` picker stays shut. */
  plainCommand?: (text: string) => boolean
  /** Takes files by paste, drop and pick. Its `beforeSend` runs first where the box holds some, and they alone may be sent. */
  attach?: BoxAttach
  /** The most a message may hold, in UTF-8 bytes of its trimmed text, and what the box says past it. */
  limit?: { bytes: number; message: string }
  /** A kept draft: the box starts from it and reports each change (the agent dock keeps one across a switch of item). */
  draft?: MessageDraft
  /** A message to put back in the box to be changed (it replaces what the box holds); applied once per seq. */
  restore?: BoxRestore | null
  /** The message is back in the box: the host drops it. */
  onRestored?: (seq: number) => void
  /** A request to put in the box (it replaces the text and is never sent); applied once per seq. */
  prefill?: AssistantPrefill | null
  /** The prefill is in the box: the host drops it. */
  onPrefillApplied?: (seq: number) => void
  /**
   * The host draws a sent message at once: Send empties the box, and a send that resolves false puts the text and
   * its picks back, before anything typed since.
   */
  clearOnSend?: boolean
  /** Chips the host keeps (the assistant's held screen picks), drawn beside the tag chips above the field. */
  extraChips?: ReactNode
  /** The host has something to send besides text (held picks): Send and Enter accept an empty text. */
  allowEmpty?: boolean
}

/**
 * The message box both dock chats render: Enter sends and Shift+Enter starts a new line; with the pickers on,
 * `/` at the start opens the command picker and `@` the tag picker. A host that offers send modes or Stop passes
 * `sendMenu` or `stop`. The text field sits behind `MessageField`.
 */
export function MessageBox({
  ref,
  look,
  label,
  placeholder,
  sendLabel,
  busy = false,
  disabled = false,
  onSend,
  sendMenu,
  stop,
  error = null,
  notice = null,
  onEdit,
  commandPicker,
  tagPicker,
  plainCommand,
  attach,
  limit,
  draft,
  restore,
  onRestored,
  prefill,
  onPrefillApplied,
  clearOnSend = false,
  extraChips,
  allowEmpty = false,
}: MessageBoxProps): ReactElement {
  const { t } = useTranslation()
  const styles: Look = LOOKS[look]
  const initial = draft?.initial ?? EMPTY_DRAFT
  const [text, setText] = useState(initial.text)
  const [caret, setCaret] = useState(0)
  // The row of the open picker an arrow key went to; null until one did, and after each change of the text.
  const [active, setActive] = useState<number | null>(null)
  // Escape closes the open picker (only one can be open) until the text changes again. A draft starts with it closed:
  // it may end in a tag, which is no search, and the first Enter would pick instead of send.
  const [dismissed, setDismissed] = useState(initial.text !== '')
  // What the person picked from the `@` popup; only those still written in the text count.
  const [picks, setPicks] = useState<AssistantTagResult[]>(initial.picks)
  const field = useRef<MessageFieldHandle | null>(null)
  const pickerBox = useRef<HTMLDivElement | null>(null)
  const fieldRow = useRef<HTMLDivElement | null>(null)
  const takeFocus = useCallback(() => {
    if (window.matchMedia(FINE_HOVER_MEDIA_QUERY).matches) field.current?.focusEnd()
  }, [])
  useImperativeHandle(ref, () => ({ takeFocus }), [takeFocus])
  const pendingCaret = useRef<number | null>(null)
  // The ref stops a second send in the same tick; the state disables the button while one is out.
  const sendingNow = useRef(false)
  const [sending, setSending] = useState(false)
  // What is in the box now, for a send that settles after more typing or after the box unmounted.
  const latest = useRef<BoxDraft>({ text, picks })
  const uploading = attach?.busy ?? false
  const blocked = busy || disabled || uploading
  const appliedSeq = useRef<number | null>(null)
  const restoredSeq = useRef<number | null>(null)
  // Bumped by each prefill and restore so the focus effect runs even when the text did not change.
  const [focusRequest, setFocusRequest] = useState(0)
  const focusPending = useRef(false)
  // What had focus when it arrived: a box that was blocked then only
  // takes focus later if the admin has not moved on in the meantime.
  const focusFrom = useRef<Element | null>(null)

  // Every change of the text and the picks goes through here, so what is latest and the kept draft follow it at once,
  // and both together.
  const write = useCallback(
    (nextText: string, nextPicks: AssistantTagResult[] = latest.current.picks) => {
      latest.current = { text: nextText, picks: nextPicks }
      setText(nextText)
      setPicks(nextPicks)
      draft?.onChange(latest.current)
    },
    [draft],
  )

  const query = commandPicker ? pickerQuery(text, caret, commandPicker.chars) : null
  const entriesFor = commandPicker?.entries
  // The same list while nothing changed: the picker scrolls to its active row for a new one.
  const offered = useMemo(() => (query === null ? undefined : entriesFor?.(query)), [entriesFor, query])
  const entries = offered ?? []
  const open =
    !blocked && !dismissed && offered !== undefined && (offered.length > 0 || commandPicker?.none !== undefined)
  const asksCommands = text.startsWith('/') ? commandPicker?.onOpen : undefined
  useEffect(() => asksCommands?.(), [asksCommands])
  const command = plainCommand?.(text) ?? false
  // Files were pasted or dropped beside a command, which takes none: the box says so until the command is gone.
  const [refusedByCommand, setRefusedByCommand] = useState(false)
  if (refusedByCommand && !command) setRefusedByCommand(false)
  // The tag query is null whenever the command query is not, so at most one popup is open.
  const tq = query === null && tagPicker && !command ? tagQuery(text, caret) : null
  const tagOpen = !blocked && !dismissed && tq !== null
  const tagSearch = useTagSearch(tagOpen ? tq.query : null, tagPicker)
  // Ordered against the query the rows were searched for, not the text typed since.
  const tagResults = useMemo(() => orderTagResults(tagSearch.data ?? [], tagSearch.searched ?? ''), [tagSearch.data, tagSearch.searched])
  // Rows and the "no matches" verdict are only trustworthy once the search has
  // caught up with the typed query; until then the popup says it is searching.
  const tagCurrent = tagResultsCurrent(tagOpen ? tq.query : null, tagSearch.searched, tagSearch)
  const tagError = tagSearch.isError ? getLocalizedError(tagSearch.error, t, 'assistant.tags.searchFailed') : null
  const anyOpen = open || tagOpen
  // A press anywhere but the box and the picker closes the picker. A row's own
  // press is inside the picker, so a pick still lands.
  useEffect(() => {
    if (!anyOpen) return
    const close = (e: MouseEvent) => {
      const target = e.target as Node | null
      if (target && (field.current?.element()?.contains(target) || pickerBox.current?.contains(target))) return
      setDismissed(true)
    }
    document.addEventListener('mousedown', close)
    return () => document.removeEventListener('mousedown', close)
  }, [anyOpen])
  // The focus leaving the field closes it too: a floating list would lie over what has the focus now.
  const onFieldBlur = (e: FocusEvent<HTMLElement>) => {
    const el = field.current?.element()
    if (!anyOpen || !el?.contains(e.target)) return
    // The browser's window lost the focus, not the field.
    if (el.contains(document.activeElement)) return
    if (!pickerBox.current?.contains(e.relatedTarget)) setDismissed(true)
  }
  const activeRow =
    active === null ? firstRow(open ? entries : []) : Math.min(active, Math.max(open ? entries.length - 1 : tagResults.length - 1, 0))

  // A pick moves the caret after the inserted command once the new text is in the box.
  useLayoutEffect(() => {
    if (pendingCaret.current === null || !field.current) return
    field.current.setCaret(pendingCaret.current)
    pendingCaret.current = null
  }, [text])

  /** Puts a draft in the box in place of what it holds, with the caret at the end, and asks for the focus. */
  const fill = useCallback(
    (next: BoxDraft) => {
      write(next.text, next.picks)
      setCaret(next.text.length)
      setActive(null)
      focusPending.current = true
      focusFrom.current = document.activeElement
      setFocusRequest((n) => n + 1)
      onEdit?.()
    },
    [write, onEdit],
  )

  // The box may mount together with the prefill (the panel was closed), and
  // nothing restores an older draft over it. The text has no space-free
  // `/token` at the caret, so the command picker stays shut.
  useEffect(() => {
    if (!prefill || appliedSeq.current === prefill.seq) return
    appliedSeq.current = prefill.seq
    fill({ text: prefill.text, picks: [] })
    setDismissed(false)
    onPrefillApplied?.(prefill.seq)
  }, [prefill, fill, onPrefillApplied])

  useEffect(() => {
    if (!restore || restoredSeq.current === restore.seq) return
    restoredSeq.current = restore.seq
    fill(restore.draft)
    // The message may end in a tag, which is no search.
    setDismissed(true)
    onRestored?.(restore.seq)
  }, [restore, fill, onRestored])

  // The words went with their files while this box was up, sent by one that is gone (a dock switch during the upload).
  const attachSent = attach?.sent ?? null
  const sentSeq = useRef(attachSent?.seq)
  useLayoutEffect(() => {
    if (attachSent === null || sentSeq.current === attachSent.seq) return
    sentSeq.current = attachSent.seq
    const { text: held } = latest.current
    if (held !== '' && held.trim() === attachSent.text) write('', [])
  }, [attachSent, write])

  // A disabled box cannot take focus: wait until the chat can take messages,
  // and drop the request if focus went elsewhere (say a form's modal) meanwhile.
  useEffect(() => {
    if (!focusPending.current || blocked || !field.current) return
    focusPending.current = false
    const now = document.activeElement
    const unmoved =
      now === null ||
      now === document.body ||
      now === focusFrom.current ||
      !!field.current.element()?.closest('aside')?.contains(now)
    if (!unmoved) return
    field.current.focusEnd()
  }, [blocked, focusRequest])

  // A box that offers send modes stays open, but the first message of a new chat locks it until the chat is read. The
  // field had the focus and loses it by being disabled: it has it again once the box opens, as `takesFocusBack` says.
  const lockedWithFocus = useRef(false)
  const noteFocus = () => {
    lockedWithFocus.current = field.current?.element()?.contains(document.activeElement) ?? false
  }
  // One that takes files locks while they upload too.
  const modes = sendMenu !== undefined || attach !== undefined
  useLayoutEffect(() => {
    if (blocked || !lockedWithFocus.current) return
    lockedWithFocus.current = false
    const el = field.current?.element()
    const now = document.activeElement
    const back = takesFocusBack({
      modes,
      fineHover: window.matchMedia(FINE_HOVER_MEDIA_QUERY).matches,
      elsewhere: now !== null && now !== document.body && !el?.contains(now),
      covered: Array.from(document.querySelectorAll('[role="dialog"][aria-modal="true"]')).some((d) => !el || !d.contains(el)),
    })
    if (back) field.current?.focusEnd()
  }, [blocked, modes])

  const over = limit !== undefined && utf8Length(text.trim()) > limit.bytes
  const tagged = countedTags(text, picks)
  const withFiles = attach !== undefined && attach.files.length > 0
  const heldCommand = commandHeld({ command, tags: tagged.length, files: withFiles })
  const empty = !text.trim() && !allowEmpty && !withFiles
  const sendOff = blocked || sending || over || heldCommand || empty

  // An upload may take minutes: the message then goes by what the host knows at its end, not at the press.
  const latestSend = useRef(onSend)
  useLayoutEffect(() => {
    latestSend.current = onSend
  })

  const submit = async (asked: ChatSendMode | null = sendMenu?.defaultMode ?? null) => {
    const mode = command ? null : asked
    const raw = text
    const trimmed = raw.trim()
    if (empty || blocked || over || heldCommand || sendingNow.current) return
    sendingNow.current = true
    setSending(true)
    const sentPicks = picks
    const tags = tagged.map(storedFromResult)
    let sent = false
    let cleared = false
    try {
      if (withFiles && !(await attach.beforeSend())) return
      if (clearOnSend) {
        write('', [])
        setCaret(0)
        cleared = true
      }
      sent = await (withFiles ? latestSend.current : onSend)(trimmed, tags, mode)
      if (sent && !clearOnSend) {
        // Clear only what was sent: text typed while the send was running stays, with the picks it holds, in
        // the box and in the kept draft. The box may have unmounted mid-send (a hop to another agent): this
        // render's `write` still clears the draft it kept.
        if (latest.current.text === raw) write('', [])
        setCaret(0)
      }
    } finally {
      // The host drew the message and the box let it go: a failed send gets its text back.
      if (cleared && !sent) {
        const back = putBack(raw, latest.current.text)
        pendingCaret.current = back.length
        write(back, latest.current.picks.reduce(addTagPick, sentPicks))
        setCaret(back.length)
      }
      sendingNow.current = false
      setSending(false)
    }
  }

  /** The box takes nothing now, or a disabled fieldset is around it (a close under way). */
  const fieldOff = () => field.current?.element()?.matches(':disabled') ?? true

  /** A disabled fieldset around the box (a close under way) reaches the field, not a floating picker: it closes unpicked. */
  const shutUnderPicker = (): boolean => {
    const off = fieldOff()
    if (off) setDismissed(true)
    return off
  }

  const pick = (entry: CommandEntry) => {
    if (shutUnderPicker()) return
    const next = applySkillPick(text, entry.command, commandPicker?.chars)
    pendingCaret.current = next.caret
    write(next.text)
    setCaret(next.caret)
    setActive(null)
    onEdit?.()
  }

  const pickTag = (r: AssistantTagResult) => {
    if (!tq || shutUnderPicker()) return
    const next = applyTagPick(text, tq.start, caret, r.label)
    pendingCaret.current = next.caret
    write(next.text, addTagPick(latest.current.picks, r))
    setCaret(next.caret)
    setActive(null)
    onEdit?.()
  }

  const onKeyDown = (e: KeyboardEvent<HTMLElement>) => {
    // An Enter that confirms an IME candidate is not a send.
    if (e.nativeEvent.isComposing) return
    // A held key repeats: the press of a button that gave the box the focus must not send what the box
    // holds, nor pick from a list.
    if (e.key === 'Enter' && !e.shiftKey && e.repeat) {
      e.preventDefault()
      return
    }
    if (tagOpen) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        if (tagResults.length === 0) return
        e.preventDefault()
        setActive(stepRow(activeRow, e.key === 'ArrowDown' ? 1 : -1, tagResults.length))
        return
      }
      // Rows still on their way: Enter and Tab wait (sending now would drop the
      // tag being typed). With nothing to pick, or after a failed search, Enter
      // sends as usual and Tab keeps its normal job. Escape and a mouse pick of
      // a visible row stay available throughout.
      if ((e.key === 'Enter' || e.key === 'Tab') && !e.shiftKey) {
        const action = tagKeyAction(tagCurrent, tagResults.length, tagSearch.isError)
        if (action !== 'pass') {
          e.preventDefault()
          if (action === 'pick') pickTag(tagResults[activeRow])
          return
        }
      }
      if (e.key === 'Escape') {
        e.preventDefault()
        // As for the command picker below: a <Modal> around the box must not close on it.
        e.stopPropagation()
        setDismissed(true)
        return
      }
    }
    if (open) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        if (entries.length === 0) return
        e.preventDefault()
        setActive(stepRow(activeRow, e.key === 'ArrowDown' ? 1 : -1, entries.length))
        return
      }
      // With nothing to pick, or no row highlighted, Enter sends as usual: the server names an unknown command.
      const picks = (e.key === 'Enter' || e.key === 'Tab') && !e.shiftKey
      if (picks && entries.length > 0 && activeRow >= 0) {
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
    if (e.key === 'Escape' && stop) {
      // Escape is the stop's alone, also while one is out: nothing around the box closes on it.
      e.preventDefault()
      e.stopPropagation()
      // A held key repeats, and a second stop would cut the next turn.
      if (!stop.busy && !e.repeat) stop.onStop()
      return
    }
    if (sendMenu) {
      const mode = sendModeForKey(e, sendMenu.defaultMode, sendMenu.modes)
      if (mode === null) return
      e.preventDefault()
      void submit(mode)
      return
    }
    if (e.key === 'Enter' && !e.shiftKey) {
      e.preventDefault()
      void submit()
    }
  }

  // The button goes disabled and then away with the turn.
  const stopFromButton = () => {
    stop?.onStop()
    takeFocus()
  }

  /** One rule for the paperclip, a paste and a drop: none adds a file beside a command, or while the box takes nothing. */
  const addFiles = (files: File[], from: { pasted?: boolean; folders?: string[] }) => {
    if (!attach || files.length + (from.folders?.length ?? 0) === 0) return
    if (fieldOff()) return
    if (command) setRefusedByCommand(true)
    else attach.onAdd(files, from)
  }

  const onPaste = (e: ClipboardEvent<HTMLElement>) => {
    const { files, folders } = filesIn(e.clipboardData)
    if (files.length + folders.length === 0) return
    // Text beside the files is pasted as ever.
    if (!e.clipboardData.types.includes('text/plain')) e.preventDefault()
    addFiles(files, { pasted: true, folders })
  }

  // Taken from the browser, which would open the file, also where the box can't have it now.
  const [dragging, setDragging] = useState(false)
  const onDragOver = (e: DragEvent<HTMLElement>) => {
    if (!e.dataTransfer.types.includes('Files')) return
    e.preventDefault()
    const off = fieldOff()
    e.dataTransfer.dropEffect = off ? 'none' : 'copy'
    setDragging(!off)
  }
  const onDrop = (e: DragEvent<HTMLElement>) => {
    setDragging(false)
    if (!e.dataTransfer.types.includes('Files')) return
    e.preventDefault()
    const { files, folders } = filesIn(e.dataTransfer)
    addFiles(files, { folders })
  }
  const takesFiles = attach && {
    onPaste,
    onDragOver,
    onDragLeave: (e: DragEvent<HTMLElement>) => {
      if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragging(false)
    },
    onDrop,
    className: dragging ? 'rounded-md ring-2 ring-indigo-400 ring-offset-4 dark:ring-indigo-500 dark:ring-offset-gray-900' : undefined,
  }

  const picker = anyOpen && (
    // A press on a heading or the scrollbar must not take the focus from the field either: that would close the picker.
    <div ref={pickerBox} className="contents" onMouseDown={(e) => e.preventDefault()}>
      {open ? (
        <CommandPicker
          entries={entries}
          active={activeRow}
          label={commandPicker?.label ?? ''}
          none={commandPicker?.none}
          onPick={pick}
          anchor={fieldRow}
          onHidden={() => setDismissed(true)}
        />
      ) : (
        <TagPicker
          results={tagResults}
          active={activeRow}
          loading={!tagCurrent}
          error={tagError}
          onPick={pickTag}
          anchor={styles.tagsFloat ? fieldRow : undefined}
          onHidden={() => setDismissed(true)}
        />
      )}
    </div>
  )

  const status = holdsBack(sending || uploading, text) ? t('chat.waiting.sending') : notice

  const sendButton =
    styles.send === 'icon' ? (
      <button
        type="button"
        onClick={() => void submit()}
        disabled={sendOff}
        aria-label={sendLabel}
        className="rounded-md bg-indigo-600 p-2 text-white hover:bg-indigo-700 disabled:opacity-50"
        data-testid={styles.testIds?.send}
      >
        <SendHorizontal className="h-4 w-4" />
      </button>
    ) : (
      <Button disabled={sendOff} onClick={() => void submit()} data-testid={styles.testIds?.send}>
        {sendLabel}
      </Button>
    )

  return (
    <div {...takesFiles}>
      <div className={styles.box}>
        <TagChips tags={tagged} />
        {extraChips}
        {attach && <BoxFiles attach={attach} onRemoved={takeFocus} />}
        <div ref={fieldRow} onBlur={onFieldBlur} className="relative flex items-end gap-2">
          {picker && (open || styles.tagsFloat) ? createPortal(picker, document.body) : picker}
          <BeforeLock locked={blocked} onLock={noteFocus} />
          <MessageField
            ref={field}
            value={text}
            onChange={(next, at) => {
              write(next)
              setCaret(at)
              setActive(null)
              setDismissed(false)
              onEdit?.()
            }}
            onCaret={setCaret}
            onKeyDown={onKeyDown}
            disabled={blocked}
            label={label}
            placeholder={placeholder}
            invalid={!!error}
            className={styles.field}
            testId={styles.testIds?.field}
          />
          {attach && (
            <AttachButton
              disabled={blocked || command}
              onPick={(files) => {
                addFiles(files, {})
                takeFocus()
              }}
            />
          )}
          {stop &&
            (styles.send === 'icon' ? (
              <button
                type="button"
                onClick={stopFromButton}
                disabled={stop.busy}
                aria-label={t('chat.send.stop')}
                className="rounded-md border border-gray-300 p-[7px] text-gray-700 hover:bg-gray-100 disabled:opacity-50 dark:border-gray-600 dark:text-gray-200 dark:hover:bg-gray-700"
              >
                <Square className="h-4 w-4" />
              </button>
            ) : (
              <Button variant="secondary" disabled={stop.busy} onClick={stopFromButton}>
                {t('chat.send.stop')}
              </Button>
            ))}
          {sendMenu ? (
            <div className="flex items-stretch gap-0.5">
              {sendButton}
              <SendMenu
                {...sendMenu}
                command={command}
                disabled={blocked}
                canSend={!sendOff}
                onPick={(mode) => void submit(mode)}
              />
            </div>
          ) : (
            sendButton
          )}
        </div>
        {over && (
          <p role="alert" className={`text-xs ${ERROR_TEXT}`}>
            {limit.message}
          </p>
        )}
        {(heldCommand || refusedByCommand) && (
          <p role="alert" className={`text-xs ${ERROR_TEXT}`}>
            {t('chat.command.noExtras')}
          </p>
        )}
        {error && (
          <p className={styles.error} role={styles.errorIsAlert ? 'alert' : undefined} data-testid={styles.testIds?.error}>
            {error}
          </p>
        )}
      </div>
      {/* Always there, so a screen reader hears what appears in it. */}
      <p role="status" className={status === null ? 'sr-only' : `mt-2 text-xs ${MUTED}`}>
        {status}
      </p>
    </div>
  )
}
