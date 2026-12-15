import { useId, useRef } from 'react'
import { flushSync } from 'react-dom'
import { useTranslation } from 'react-i18next'
import type { ContextField, TransitionActionType } from '@/api/transitionActionTypes'
import {
  CONTEXT_FIELDS,
  ITEM_PLACEHOLDERS,
  MAX_PROMPT_LENGTH,
  insertPlaceholder,
  promptError,
  promptLength,
  promptRequired,
  untickedContextFields,
  usesSession,
} from '@/utils/transitionActions'

// The prompt's label by action type, so a new type has to choose one. A run's prompt follows its skill or is the
// whole message; only end_session's is a final one.
const PROMPT_LABEL: Record<TransitionActionType, string> = {
  start_session: 'admin.workflowActions.prompt',
  prompt_session: 'admin.workflowActions.prompt',
  end_session: 'admin.workflowActions.promptOptional',
  run_agent: 'admin.workflowActions.promptOptionalRun',
}

interface PromptEditorProps {
  value: string
  onChange: (value: string) => void
  actionType: TransitionActionType
  contextFields: readonly ContextField[]
  /** Show the "prompt required" error, which waits for the first save attempt. */
  showRequired: boolean
  /** The translated "a skill or a prompt" error of a run_agent action; the form sets it after the first save attempt. */
  runContentError?: string
}

export function PromptEditor({ value, onChange, actionType, contextFields, showRequired, runContentError }: PromptEditorProps) {
  const { t, i18n } = useTranslation()
  const id = useId()
  const textareaRef = useRef<HTMLTextAreaElement>(null)
  const nf = new Intl.NumberFormat(i18n.language)
  const length = promptLength(value)
  const required = promptRequired(actionType)

  const error = promptError(actionType, value)
  let errorText: string | null = null
  if (error?.kind === 'required') {
    if (showRequired) {
      errorText = t('errors.transition_action_prompt_required', {
        type: t(`admin.workflowActions.types.${actionType}`),
      })
    }
  } else if (error?.kind === 'too_long') {
    errorText = t('errors.transition_action_prompt_too_long', { max: nf.format(MAX_PROMPT_LENGTH) })
  } else if (error?.kind === 'malformed') {
    errorText = t('errors.transition_action_malformed_placeholder')
  } else if (error?.kind === 'unknown') {
    errorText = t('errors.transition_action_unknown_placeholder', { placeholder: error.name })
  }

  // A run_agent action sends no context fields, so there is nothing to tick and no context placeholder to offer.
  const hasContext = usesSession(actionType)
  const unticked = hasContext ? untickedContextFields(value, contextFields) : []

  function insert(name: string) {
    const el = textareaRef.current
    if (!el) return
    const { text, cursor } = insertPlaceholder(value, el.selectionStart, el.selectionEnd, name)
    // Commit the new value before moving the caret, so typing right after a
    // click lands after the token rather than racing a deferred focus.
    flushSync(() => onChange(text))
    el.focus()
    el.setSelectionRange(cursor, cursor)
  }

  function group(label: string, names: readonly string[]) {
    return (
      <div>
        <p className="mb-1 text-xs font-medium text-gray-500 dark:text-gray-400">{label}</p>
        <div className="flex flex-wrap gap-1.5">
          {names.map((name) => (
            <button
              key={name}
              type="button"
              aria-label={t('admin.workflowActions.insertPlaceholder', { token: `{{${name}}}` })}
              // Keep focus (and the selection) in the textarea while the button is pressed.
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => insert(name)}
              className="rounded border border-gray-300 bg-white px-1.5 py-0.5 font-mono text-xs text-gray-700 hover:bg-gray-50 focus:outline-none focus:ring-2 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-200 dark:hover:bg-gray-700"
            >
              {`{{${name}}}`}
            </button>
          ))}
        </div>
      </div>
    )
  }

  return (
    <div className="space-y-2">
      <div>
        <label htmlFor={id} className="mb-1 block text-sm font-medium text-gray-700 dark:text-gray-300">
          {t(PROMPT_LABEL[actionType])}
          {required && <span className="text-red-500" aria-hidden="true"> *</span>}
        </label>
        <textarea
          id={id}
          ref={textareaRef}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          rows={10}
          className="block w-full resize-y rounded-md border border-gray-300 px-3 py-2 font-mono text-sm shadow-sm focus:border-indigo-500 focus:outline-none focus:ring-2 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100"
        />
        <p
          className={`mt-1 text-right text-xs ${
            length > MAX_PROMPT_LENGTH ? 'text-red-600 dark:text-red-400' : 'text-gray-500 dark:text-gray-400'
          }`}
        >
          {`${nf.format(length)} / ${nf.format(MAX_PROMPT_LENGTH)}`}
        </p>
      </div>
      {actionType === 'run_agent' && (
        <p className="text-xs text-gray-500 dark:text-gray-400">{t('admin.workflowActions.runPromptHelp')}</p>
      )}
      {(errorText ?? runContentError) && (
        <p className="text-sm text-red-600 dark:text-red-400">{errorText ?? runContentError}</p>
      )}
      {unticked.length > 0 && (
        <p className="text-sm text-amber-600 dark:text-amber-400">
          {t('admin.workflowActions.untickedFields', {
            fields: unticked.map((f) => t(`admin.workflowActions.fields.${f}`)).join(', '),
          })}
        </p>
      )}
      <div className="space-y-2">
        {hasContext && group(t('admin.workflowActions.placeholderGroupContext'), CONTEXT_FIELDS)}
        {group(t('admin.workflowActions.placeholderGroupItem'), ITEM_PLACEHOLDERS)}
      </div>
      <p className="text-xs text-gray-500 dark:text-gray-400">
        {t('admin.workflowActions.placeholderSyntax', { example: '{{title}}' })}
      </p>
      <p className="text-xs text-gray-500 dark:text-gray-400">
        {t('admin.workflowActions.escapeBraces', { open: '{{', close: '}}', escapedOpen: '\\{{', escapedClose: '\\}}' })}
      </p>
    </div>
  )
}
