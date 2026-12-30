import { Component, useImperativeHandle, useRef } from 'react'
import type { KeyboardEvent, ReactElement, Ref } from 'react'

/** What the message box asks of its text field, so a richer field (ADEVT-404) can replace the textarea in one place. */
export interface MessageFieldHandle {
  /** The field's outermost element, for "is this press or focus inside the box" checks. */
  element(): HTMLElement | null
  /** Puts the caret at `pos` without moving focus. */
  setCaret(pos: number): void
  /** Focuses the field with the caret after the last character. */
  focusEnd(): void
}

interface BeforeLockProps {
  locked: boolean
  /** The field is about to be disabled, and still has the focus if it had it. */
  onLock: () => void
}

/**
 * Calls `onLock` as `locked` comes on, before the page changes. An effect runs too late to ask who has the focus: some
 * browsers take it from a field in the step that disables it, others a moment later. Only a class can look before that.
 */
export class BeforeLock extends Component<BeforeLockProps> {
  getSnapshotBeforeUpdate(prev: BeforeLockProps): null {
    if (this.props.locked && !prev.locked) this.props.onLock()
    return null
  }

  // React warns about a snapshot nothing takes.
  componentDidUpdate(): void {}

  render(): null {
    return null
  }
}

interface MessageFieldProps {
  ref?: Ref<MessageFieldHandle>
  value: string
  /** The person typed: the new text and the caret's offset in it. */
  onChange: (text: string, caret: number) => void
  /** The caret moved without a change of text. */
  onCaret: (caret: number) => void
  onKeyDown: (e: KeyboardEvent<HTMLElement>) => void
  disabled: boolean
  /** The field's accessible name. */
  label: string
  placeholder: string
  invalid: boolean
  className: string
  testId?: string
}

/** The message box's text field: a two-row textarea today. */
export function MessageField({
  ref,
  value,
  onChange,
  onCaret,
  onKeyDown,
  disabled,
  label,
  placeholder,
  invalid,
  className,
  testId,
}: MessageFieldProps): ReactElement {
  const area = useRef<HTMLTextAreaElement | null>(null)
  useImperativeHandle(
    ref,
    () => ({
      element: () => area.current,
      setCaret: (pos) => area.current?.setSelectionRange(pos, pos),
      focusEnd: () => {
        const el = area.current
        if (!el) return
        el.focus()
        el.setSelectionRange(el.value.length, el.value.length)
      },
    }),
    [],
  )
  return (
    <textarea
      ref={area}
      value={value}
      onChange={(e) => onChange(e.target.value, e.target.selectionStart)}
      onSelect={(e) => onCaret(e.currentTarget.selectionStart)}
      onKeyDown={onKeyDown}
      disabled={disabled}
      rows={2}
      placeholder={placeholder}
      aria-label={label}
      aria-invalid={invalid ? true : undefined}
      className={className}
      data-testid={testId}
    />
  )
}
