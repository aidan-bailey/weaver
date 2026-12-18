import { useState, type ReactElement, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import {
  isLongPrompt,
  patchSettings,
  promptChange,
  type ActionEdit,
  type SettingField,
  type TransitionActionsSave,
} from '@/utils/transitionActionApproval'
import { defaultPolicyOf, runsAgentChat } from '@/utils/transitionActions'

const COLLAPSED_LINES = 12

// A type, policy or context field the app has no translation for shows as the
// model sent it: the server judges validity, not the card.
const typeLabel = (t: TFunction, v: string) => t(`admin.workflowActions.types.${v}`, { defaultValue: v })
const policyLabel = (t: TFunction, v: string) => t(`admin.workflowActions.policies.${v}`, { defaultValue: v })
const fieldLabel = (t: TFunction, v: string) => t(`admin.workflowActions.fields.${v}`, { defaultValue: v })

const FIELD_LABEL_KEY: Record<SettingField, string> = {
  action_type: 'admin.workflowActions.actionType',
  agent: 'assistant.actionCard.agent',
  skill_name: 'assistant.actionCard.skillName',
  session_policy: 'admin.workflowActions.sessionPolicy',
  context_fields: 'admin.workflowActions.contextFields',
  enabled: 'admin.workflowActions.enabled',
  post_output_as_comment: 'admin.workflowActions.postOutputAsComment',
  allow_home_repo: 'admin.workflowActions.allowHomeRepo',
  continue_branch: 'admin.workflowActions.continueBranch',
}

function settingValue(t: TFunction, field: SettingField, value: unknown): ReactNode {
  switch (field) {
    case 'action_type':
      return typeLabel(t, String(value))
    case 'agent':
      // An agent shows by its key, as the model named it, in mono like an action ID.
      return typeof value === 'string' && value !== '' ? <span className="font-mono">{value}</span> : t('assistant.actionCard.none')
    case 'skill_name':
      // A skill is named without its slash; show it as it is typed in the chat.
      return typeof value === 'string' && value !== '' ? `/${value}` : t('assistant.actionCard.none')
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

function Prompt({ children }: { children: ReactNode }): ReactElement {
  const { t } = useTranslation()
  return (
    <div className="space-y-1">
      <div className="text-xs font-medium text-gray-500 dark:text-gray-400">{t('admin.workflowActions.prompt')}</div>
      {children}
    </div>
  )
}

// The head of one action's block; an action ID shows in full, in mono, so two
// changes in one call stay apart.
function ActionHead({ children }: { children: ReactNode }): ReactElement {
  return <p className="text-xs font-semibold text-gray-900 dark:text-gray-100 break-words">{children}</p>
}

function ActionId({ id }: { id: string }): ReactElement {
  return <span className="font-mono font-normal break-words">{id}</span>
}

function ActionBlock({ edit }: { edit: ActionEdit }): ReactElement {
  const { t } = useTranslation()
  switch (edit.kind) {
    case 'create': {
      const f = edit.fields
      // A run_agent action runs in the mover's chat, which no session policy, context field or post-output setting applies to.
      const chat = runsAgentChat(f.action_type)
      // The model may send a type the app doesn't know; the server judges it, so fall back to the common default.
      const fallbackPolicy = defaultPolicyOf(f.action_type) ?? 'reuse_or_new'
      const policy = f.session_policy
        ? policyLabel(t, f.session_policy)
        : t('assistant.actionCard.defaultPolicy', { policy: policyLabel(t, fallbackPolicy) })
      const contextFields =
        f.context_fields && f.context_fields.length > 0
          ? f.context_fields.map((c) => fieldLabel(t, c)).join(', ')
          : t('assistant.actionCard.none')
      return (
        <>
          <ActionHead>{t('assistant.actionCard.newAction')}</ActionHead>
          <Row label={t('admin.workflowActions.actionType')}>{typeLabel(t, f.action_type)}</Row>
          {f.agent && (
            <Row label={t('assistant.actionCard.agent')}>{settingValue(t, 'agent', f.agent)}</Row>
          )}
          {f.skill_name && <Row label={t('assistant.actionCard.skillName')}>{settingValue(t, 'skill_name', f.skill_name)}</Row>}
          {!chat && <Row label={t('admin.workflowActions.sessionPolicy')}>{policy}</Row>}
          {!chat && <Row label={t('admin.workflowActions.contextFields')}>{contextFields}</Row>}
          <Row label={t('admin.workflowActions.enabled')}>
            {f.enabled === false ? t('assistant.actionCard.off') : t('assistant.actionCard.on')}
          </Row>
          {!chat && (
            <Row label={t('admin.workflowActions.postOutputAsComment')}>
              {f.post_output_as_comment ? t('assistant.actionCard.on') : t('assistant.actionCard.off')}
            </Row>
          )}
          {(f.action_type === 'start_session' || f.allow_home_repo) && (
            <Row label={t('admin.workflowActions.allowHomeRepo')}>
              {f.allow_home_repo ? t('assistant.actionCard.on') : t('assistant.actionCard.off')}
            </Row>
          )}
          {(f.action_type === 'start_session' || f.continue_branch) && (
            <Row label={t('admin.workflowActions.continueBranch')}>
              {f.continue_branch ? t('assistant.actionCard.on') : t('assistant.actionCard.off')}
            </Row>
          )}
          {f.prompt ? (
            <Prompt>
              <PromptText text={f.prompt} />
            </Prompt>
          ) : null}
        </>
      )
    }
    case 'update': {
      const prompt = promptChange(edit.patch)
      return (
        <>
          <ActionHead>
            {t('assistant.actionCard.changeAction')} <ActionId id={edit.id} />
          </ActionHead>
          {patchSettings(edit.patch).map((row) => (
            <Row key={row.field} label={t(FIELD_LABEL_KEY[row.field])}>
              {settingValue(t, row.field, row.value)}
            </Row>
          ))}
          {prompt.kind === 'cleared' && (
            <Prompt>
              <div className="text-xs text-gray-700 dark:text-gray-300">{t('assistant.actionCard.promptCleared')}</div>
            </Prompt>
          )}
          {prompt.kind === 'set' && (
            <Prompt>
              <PromptText text={prompt.text} />
            </Prompt>
          )}
        </>
      )
    }
    case 'disable':
      return (
        <>
          <ActionHead>
            {t('assistant.actionCard.switchOff')} <ActionId id={edit.id} />
          </ActionHead>
          <p className="text-xs text-gray-700 dark:text-gray-300">{t('assistant.actionCard.disableNote')}</p>
        </>
      )
    case 'enable':
      return (
        <ActionHead>
          {t('assistant.actionCard.switchOn')} <ActionId id={edit.id} />
        </ActionHead>
      )
  }
}

const BLOCK_CLASS = 'space-y-1 border-t border-amber-200 pt-1.5 dark:border-amber-700/50'

/**
 * The body of a pending approval card for save_transition_actions: each action
 * the call creates or changes, with its settings and full prompt as plain
 * text, then the new order when it reorders. It renders from the tool input
 * alone, showing the workflow and transition as the model named them.
 */
export function TransitionActionApproval({ save }: { save: TransitionActionsSave }): ReactElement {
  const { t } = useTranslation()
  return (
    <div className="space-y-1.5" data-testid="assistant-action-card">
      <p className="text-sm font-medium text-gray-900 dark:text-gray-100 break-words">
        {t('assistant.actionCard.title', { transition: save.transition })}
      </p>
      <div className="text-xs text-gray-700 dark:text-gray-300 break-words">
        {t('assistant.actionCard.workflow', { name: save.workflow })}
      </div>
      {save.actions.map((edit, i) => (
        <div key={i} className={BLOCK_CLASS} data-testid="assistant-action-edit">
          <ActionBlock edit={edit} />
        </div>
      ))}
      {save.order && (
        <div className={BLOCK_CLASS}>
          <ActionHead>{t('assistant.actionCard.newOrder')}</ActionHead>
          <ol className="list-decimal space-y-0.5 pl-5 text-xs text-gray-700 dark:text-gray-300">
            {save.order.map((id, i) => (
              <li key={`${id}-${i}`} className="font-mono break-words">
                {id}
              </li>
            ))}
          </ol>
        </div>
      )}
    </div>
  )
}
