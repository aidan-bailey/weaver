import { useState, type ReactElement, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { useQuery } from '@tanstack/react-query'
import type { TFunction } from 'i18next'
import { listTransitionActions } from '@/api/transitionActions'
import type { TransitionAction } from '@/api/transitionActionTypes'
import { transitionActionsKey } from '@/hooks/useTransitionActions'
import { useWorkflow } from '@/hooks/useWorkflows'
import { MemoryDiffView } from '@/components/repositories/memories/MemoryDiffView'
import {
  isLongPrompt,
  promptChange,
  promptStart,
  settingChanges,
  type SettingChange,
  type TransitionActionChange,
} from '@/utils/transitionActionApproval'
import { transitionLabel } from '@/utils/workflowStatus'

const COLLAPSED_LINES = 12

// A type, policy or context field the app has no translation for shows as the
// model sent it: the server judges validity, not the card.
const typeLabel = (t: TFunction, v: string) => t(`admin.workflowActions.types.${v}`, { defaultValue: v })
const policyLabel = (t: TFunction, v: string) => t(`admin.workflowActions.policies.${v}`, { defaultValue: v })
const fieldLabel = (t: TFunction, v: string) => t(`admin.workflowActions.fields.${v}`, { defaultValue: v })

const FIELD_LABEL_KEY: Record<SettingChange['field'], string> = {
  action_type: 'admin.workflowActions.actionType',
  session_policy: 'admin.workflowActions.sessionPolicy',
  context_fields: 'admin.workflowActions.contextFields',
  enabled: 'admin.workflowActions.enabled',
  post_output_as_comment: 'admin.workflowActions.postOutputAsComment',
}

function settingValue(t: TFunction, field: SettingChange['field'], value: unknown): string {
  switch (field) {
    case 'action_type':
      return typeLabel(t, String(value))
    case 'session_policy':
      return policyLabel(t, String(value))
    case 'context_fields': {
      const fields = Array.isArray(value) ? (value as string[]) : []
      return fields.length === 0 ? t('assistant.actionCard.none') : fields.map((f) => fieldLabel(t, f)).join(', ')
    }
    default:
      return value ? t('assistant.actionCard.on') : t('assistant.actionCard.off')
  }
}

const PRE_CLASS =
  'whitespace-pre-wrap break-words rounded-md border border-amber-200 bg-white p-2 font-mono text-xs text-gray-900 dark:border-amber-700/50 dark:bg-gray-900 dark:text-gray-100'

function PromptText({ text }: { text: string }): ReactElement {
  const { t } = useTranslation()
  const [expanded, setExpanded] = useState(false)
  const long = isLongPrompt(text)
  const shown = long && !expanded ? text.split('\n').slice(0, COLLAPSED_LINES).join('\n') : text
  return (
    <div>
      <pre className={PRE_CLASS}>{shown}</pre>
      {long && (
        <button
          type="button"
          onClick={() => setExpanded((v) => !v)}
          className="mt-1 text-xs font-medium text-indigo-700 hover:underline dark:text-indigo-300"
        >
          {expanded ? t('assistant.actionCard.showLess') : t('assistant.actionCard.showFull')}
        </button>
      )}
    </div>
  )
}

function Row({ label, children }: { label: string; children: ReactNode }): ReactElement {
  return (
    <div className="text-xs text-gray-700 dark:text-gray-300">
      <span className="font-medium text-gray-500 dark:text-gray-400">{label}: </span>
      <span className="break-words">{children}</span>
    </div>
  )
}

function Headline({ children }: { children: ReactNode }): ReactElement {
  return <p className="text-sm font-medium text-gray-900 dark:text-gray-100 break-words">{children}</p>
}

/**
 * The body of a pending approval card for a transition action write: what the
 * change does, with the full prompt as plain text. It renders from the tool
 * input alone while the workflow or the transition's actions load, or if they
 * fail to load, so it never holds the approval buttons back.
 */
export function TransitionActionApproval({ change }: { change: TransitionActionChange }): ReactElement {
  const { t } = useTranslation()
  const { workflowId, transitionId } = change

  const workflow = useWorkflow(workflowId)
  const needsList = change.kind !== 'create'
  const list = useQuery({
    queryKey: transitionActionsKey(workflowId, transitionId),
    queryFn: () => listTransitionActions(workflowId, transitionId),
    enabled: needsList,
  })

  // A response of the wrong shape counts as not loaded, so the card falls back
  // to the tool input instead of throwing during render.
  const transitions = Array.isArray(workflow.data?.transitions) ? workflow.data.transitions : undefined
  const transition = transitions?.find((tr) => tr.id === transitionId)
  const transitionText = transition
    ? transitionLabel(t, transition.from_status, transition.to_status, workflow.data?.statuses ?? [])
    : t('assistant.actionCard.transitionId', { id: transitionId })

  const actions: TransitionAction[] | undefined = Array.isArray(list.data) ? list.data : undefined
  const current =
    change.kind === 'create' || change.kind === 'reorder' ? undefined : actions?.find((a) => a.id === change.actionId)
  const gone =
    change.kind !== 'create' && change.kind !== 'reorder' && actions !== undefined && current === undefined

  const patchType = change.kind === 'update' ? change.patch.action_type : undefined
  const typeKey =
    change.kind === 'create' ? change.fields.action_type : (current?.action_type ?? patchType)
  const type = typeKey ? typeLabel(t, typeKey) : t('assistant.actionCard.agenticType')

  let body: ReactNode
  switch (change.kind) {
    case 'create': {
      const f = change.fields
      const defaultPolicy = f.action_type === 'end_session' ? 'end' : 'reuse_or_new'
      const policy = f.session_policy
        ? policyLabel(t, f.session_policy)
        : t('assistant.actionCard.defaultPolicy', { policy: policyLabel(t, defaultPolicy) })
      const contextFields =
        f.context_fields && f.context_fields.length > 0
          ? f.context_fields.map((c) => fieldLabel(t, c)).join(', ')
          : t('assistant.actionCard.none')
      body = (
        <>
          <Headline>{t('assistant.actionCard.create', { transition: transitionText })}</Headline>
          {workflow.data && (
            <div className="text-xs text-gray-700 dark:text-gray-300 break-words">
              {t('assistant.actionCard.workflow', { name: workflow.data.name })}
            </div>
          )}
          <Row label={t('admin.workflowActions.actionType')}>{type}</Row>
          <Row label={t('admin.workflowActions.sessionPolicy')}>{policy}</Row>
          <Row label={t('admin.workflowActions.contextFields')}>{contextFields}</Row>
          <Row label={t('admin.workflowActions.enabled')}>
            {f.enabled === false ? t('assistant.actionCard.off') : t('assistant.actionCard.on')}
          </Row>
          <Row label={t('admin.workflowActions.postOutputAsComment')}>
            {f.post_output_as_comment ? t('assistant.actionCard.on') : t('assistant.actionCard.off')}
          </Row>
          {f.prompt ? (
            <div className="space-y-1">
              <div className="text-xs font-medium text-gray-500 dark:text-gray-400">{t('admin.workflowActions.prompt')}</div>
              <PromptText text={f.prompt} />
            </div>
          ) : null}
        </>
      )
      break
    }
    case 'update': {
      const rows = settingChanges(current, change.patch)
      const prompt = promptChange(current, change.patch)
      body = (
        <>
          <Headline>{t('assistant.actionCard.update', { type, transition: transitionText })}</Headline>
          {gone && <GoneNote />}
          {rows.map((row) => (
            <Row key={row.field} label={t(FIELD_LABEL_KEY[row.field])}>
              {row.before === undefined
                ? settingValue(t, row.field, row.after)
                : `${settingValue(t, row.field, row.before)} → ${settingValue(t, row.field, row.after)}`}
            </Row>
          ))}
          {prompt.kind !== 'none' && (
            <div className="space-y-1">
              <div className="text-xs font-medium text-gray-500 dark:text-gray-400">{t('admin.workflowActions.prompt')}</div>
              {prompt.kind === 'diff' && (
                <MemoryDiffView key={change.actionId} oldText={prompt.before} newText={prompt.after} />
              )}
              {prompt.kind === 'cleared' && (
                <div className="text-xs text-gray-700 dark:text-gray-300">{t('assistant.actionCard.promptCleared')}</div>
              )}
              {prompt.kind === 'set' && <PromptText text={prompt.text} />}
            </div>
          )}
        </>
      )
      break
    }
    case 'disable':
      body = (
        <>
          <Headline>{t('assistant.actionCard.disable', { type, transition: transitionText })}</Headline>
          {gone ? (
            <GoneNote />
          ) : (
            <p className="text-xs text-gray-700 dark:text-gray-300">{t('assistant.actionCard.disableNote')}</p>
          )}
        </>
      )
      break
    case 'enable':
      body = (
        <>
          <Headline>{t('assistant.actionCard.enable', { type, transition: transitionText })}</Headline>
          {gone && <GoneNote />}
        </>
      )
      break
    case 'delete':
      body = (
        <>
          <Headline>{t('assistant.actionCard.delete', { type, transition: transitionText })}</Headline>
          {gone && <GoneNote />}
          {current?.prompt ? <pre className={PRE_CLASS}>{promptStart(current.prompt)}</pre> : null}
        </>
      )
      break
    case 'reorder':
      body = (
        <>
          <Headline>{t('assistant.actionCard.reorder', { transition: transitionText })}</Headline>
          <ol className="list-decimal space-y-1 pl-5 text-xs text-gray-700 dark:text-gray-300">
            {change.actionIds.map((id, i) => {
              const action = actions?.find((a) => a.id === id)
              return (
                <li key={`${id}-${i}`} className="break-words">
                  {!actions ? (
                    <span className="font-mono">{id}</span>
                  ) : action ? (
                    <>
                      <span className="font-medium">{typeLabel(t, action.action_type)}</span>
                      {action.prompt ? ` · ${promptStart(action.prompt, 80)}` : ''}
                    </>
                  ) : (
                    t('assistant.actionCard.actionGone')
                  )}
                </li>
              )
            })}
          </ol>
        </>
      )
      break
  }

  return (
    <div className="space-y-1.5" data-testid="assistant-action-card">
      {body}
    </div>
  )
}

function GoneNote(): ReactElement {
  const { t } = useTranslation()
  return <p className="text-xs font-medium text-red-700 dark:text-red-400">{t('assistant.actionCard.actionGone')}</p>
}
