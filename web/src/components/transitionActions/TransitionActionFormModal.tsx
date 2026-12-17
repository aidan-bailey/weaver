import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Modal } from '@/components/ui/Modal'
import { Input } from '@/components/ui/Input'
import { Select } from '@/components/ui/Select'
import { Toggle } from '@/components/ui/Toggle'
import { Button } from '@/components/ui/Button'
import type { WorkflowStatus, WorkflowTransition } from '@/api/workflows'
import type {
  ContextField,
  SessionPolicy,
  TransitionAction,
  TransitionActionInput,
  TransitionActionType,
} from '@/api/transitionActionTypes'
import {
  ACTION_TYPES,
  actionAllowsHomeRepo,
  actionContinuesBranch,
  actionTakesAgent,
  actionAgentsFor,
  actionTakesSkill,
  agentError,
  agentOfType,
  agentPayload,
  CONTEXT_FIELDS,
  POLICIES_BY_TYPE,
  policyAfterTypeChange,
  postOutputTaken,
  promptError,
  runContentError,
  selectedAgent,
  skillNameError,
  startAgentOptions,
  usesSession,
} from '@/utils/transitionActions'
import { getLocalizedError } from '@/utils/apiError'
import {
  useCreateTransitionAction,
  useTransitionActionOptions,
  useUpdateTransitionAction,
} from '@/hooks/useTransitionActions'
import { TransitionBadges } from './TransitionBadges'
import { PromptEditor } from './PromptEditor'

interface TransitionActionFormModalProps {
  workflowId: string
  transition: WorkflowTransition
  statuses: readonly WorkflowStatus[]
  /** The action to edit, or null to create one. */
  action: TransitionAction | null
  /** The transition's actions, to see whether another one posts its output. */
  actions: readonly TransitionAction[]
  onClose: () => void
  onSaved: (action: TransitionAction) => void
}

interface FormState {
  action_type: TransitionActionType
  session_policy: SessionPolicy
  prompt: string
  /** The run_agent action's agent (a chat agent); '' until one is chosen, when the options' first stands in (see selectedAgent). */
  agent: string
  /** The start_session action's agent (a session agent): none until picked. A type change keeps both. */
  start_agent: string
  skill_name: string
  context_fields: ContextField[]
  post_output_as_comment: boolean
  allow_home_repo: boolean
  continue_branch: boolean
  enabled: boolean
}

function initialState(action: TransitionAction | null, postTaken: boolean): FormState {
  if (!action) {
    const agents = actionAgentsFor('start_session', null)
    return {
      action_type: 'start_session',
      session_policy: 'reuse_or_new',
      prompt: '',
      agent: agents.runAgent,
      start_agent: agents.startAgent,
      skill_name: '',
      context_fields: [],
      post_output_as_comment: !postTaken,
      allow_home_repo: false,
      continue_branch: false,
      enabled: true,
    }
  }
  const agents = actionAgentsFor(action.action_type, action.agent)
  return {
    action_type: action.action_type,
    session_policy: action.session_policy,
    prompt: action.prompt ?? '',
    agent: agents.runAgent,
    start_agent: agents.startAgent,
    skill_name: action.skill_name ?? '',
    context_fields: action.context_fields,
    // A row from before the one-per-transition rule may post alongside another; saving it clears the flag.
    post_output_as_comment: action.post_output_as_comment && !postTaken,
    allow_home_repo: action.allow_home_repo,
    continue_branch: action.continue_branch,
    enabled: action.enabled,
  }
}

function agentsOf(f: FormState) {
  return { runAgent: f.agent, startAgent: f.start_agent }
}

function sameState(a: FormState, b: FormState): boolean {
  return (
    a.action_type === b.action_type &&
    a.session_policy === b.session_policy &&
    a.prompt === b.prompt &&
    agentOfType(a.action_type, agentsOf(a)) === agentOfType(b.action_type, agentsOf(b)) &&
    a.skill_name === b.skill_name &&
    a.post_output_as_comment === b.post_output_as_comment &&
    a.allow_home_repo === b.allow_home_repo &&
    a.continue_branch === b.continue_branch &&
    a.enabled === b.enabled &&
    a.context_fields.length === b.context_fields.length &&
    a.context_fields.every((f) => b.context_fields.includes(f))
  )
}

export function TransitionActionFormModal({
  workflowId,
  transition,
  statuses,
  action,
  actions,
  onClose,
  onSaved,
}: TransitionActionFormModalProps) {
  const { t } = useTranslation()
  const postTaken = postOutputTaken(actions, action?.id ?? null)
  const [initial] = useState(() => initialState(action, postTaken))
  const [form, setForm] = useState<FormState>(initial)
  const [showRequired, setShowRequired] = useState(false)
  const [saveError, setSaveError] = useState<string | null>(null)
  const create = useCreateTransitionAction(workflowId)
  const update = useUpdateTransitionAction(workflowId)
  const pending = create.isPending || update.isPending
  const dirty = !sameState(form, initial)
  const isRun = !usesSession(form.action_type)
  const options = useTransitionActionOptions()
  const agentOptions = options.data?.agents
  // Failed only with nothing to show: a background refetch that fails keeps the cached list usable.
  const optionsFailed = options.isError && !options.data
  const agent = selectedAgent(form.agent, agentOptions)
  const startsAsAgent = actionTakesAgent(form.action_type) === 'optional'
  // An API older than this app answers without session_agents: the select then offers no agent only.
  const startAgentChoices = startAgentOptions(options.data?.session_agents ?? [], form.start_agent, t('admin.workflowActions.noAgent'))
  // The list holds only agents a move may run; an action's own agent stays selectable when it is missing (turned off or deleted).
  const agentChoices = [
    ...(agentOptions ?? []).map((a) => ({ key: a.key, name: a.name })),
    ...(agent !== '' && !agentOptions?.some((a) => a.key === agent) ? [{ key: agent, name: agent }] : []),
  ]
  // A run_agent action with no agent to run waits for the first save attempt, as the skill-or-prompt check does.
  const agentKey = agentError(form.action_type, agent)
  // Both agent selects say when the options failed to load: an empty list is not "no agents".
  const optionsErrorText = optionsFailed ? getLocalizedError(options.error, t, 'admin.workflowActions.agentOptionsError') : undefined
  const agentErrorText = optionsErrorText ?? (agentKey && showRequired ? t(agentKey) : undefined)
  const skillKey = skillNameError(form.action_type, form.skill_name)
  // A malformed name shows as soon as there is one.
  const skillError = skillKey ? t(skillKey) : undefined
  const runContentKey = runContentError(form.action_type, form.skill_name, form.prompt)
  // "A skill or a prompt" waits for the first save attempt.
  const runContentText = runContentKey && showRequired ? t(runContentKey) : undefined

  function patch(changes: Partial<FormState>) {
    setForm((f) => ({ ...f, ...changes }))
  }

  function changeType(type: TransitionActionType) {
    setForm((f) => ({
      ...f,
      action_type: type,
      session_policy: policyAfterTypeChange(type, f.session_policy),
    }))
  }

  function toggleField(field: ContextField, checked: boolean) {
    setForm((f) => ({
      ...f,
      context_fields: checked ? [...f.context_fields, field] : f.context_fields.filter((x) => x !== field),
    }))
  }

  function save() {
    setShowRequired(true)
    setSaveError(null)
    if (
      agentKey ||
      skillNameError(form.action_type, form.skill_name) ||
      runContentError(form.action_type, form.skill_name, form.prompt) ||
      promptError(form.action_type, form.prompt)
    ) {
      return
    }
    // A run_agent action runs in the mover's chat: it sends no context fields and posts no comment.
    const body: TransitionActionInput = {
      action_type: form.action_type,
      session_policy: form.session_policy,
      prompt: form.prompt,
      // An unchanged agent is left out; an update clears a start's agent with '', which a null would leave in place.
      agent: agentPayload(action, form.action_type, { runAgent: agent, startAgent: form.start_agent }),
      // An empty skill clears one left by a type change; the server refuses a skill on a type that takes none.
      skill_name: actionTakesSkill(form.action_type) ? form.skill_name : '',
      context_fields: isRun ? [] : CONTEXT_FIELDS.filter((f) => form.context_fields.includes(f)),
      post_output_as_comment: !isRun && form.post_output_as_comment && !postTaken,
      allow_home_repo: actionAllowsHomeRepo(form.action_type, form.allow_home_repo),
      continue_branch: actionContinuesBranch(form.action_type, form.continue_branch),
      enabled: form.enabled,
    }
    const callbacks = {
      onSuccess: (result: TransitionAction) => {
        onSaved(result)
        onClose()
      },
      onError: (err: unknown) => setSaveError(getLocalizedError(err, t, 'admin.workflowActions.saveError')),
    }
    if (action) {
      update.mutate({ transitionId: transition.id, actionId: action.id, patch: body }, callbacks)
    } else {
      create.mutate({ transitionId: transition.id, input: body }, callbacks)
    }
  }

  return (
    <Modal
      open
      onClose={onClose}
      dismissable={!dirty}
      title={action ? t('admin.workflowActions.editTitle') : t('admin.workflowActions.addTitle')}
      className="!max-w-2xl"
    >
      <div className="space-y-4">
        <TransitionBadges from={transition.from_status} to={transition.to_status} statuses={statuses} />

        <div className="space-y-1">
          <Select
            label={t('admin.workflowActions.actionType')}
            value={form.action_type}
            onChange={(e) => changeType(e.target.value as TransitionActionType)}
          >
            {ACTION_TYPES.map((type) => (
              <option key={type} value={type}>
                {t(`admin.workflowActions.types.${type}`)}
              </option>
            ))}
          </Select>
          <p className="text-xs text-gray-500 dark:text-gray-400">
            {t(`admin.workflowActions.typeHelp.${form.action_type}`)}
          </p>
        </div>

        {isRun && (
          <div className="space-y-1">
            <Select
              label={t('admin.workflowActions.agent')}
              requiredMarker
              value={agent}
              onChange={(e) => patch({ agent: e.target.value })}
              error={agentErrorText}
              // Without the options there is nothing to pick from; the current value stays, and Save stays possible for another type.
              disabled={optionsFailed}
            >
              {agent === '' && (
                <option value="" disabled>
                  {t('admin.workflowActions.chooseAgent')}
                </option>
              )}
              {agentChoices.map((a) => (
                <option key={a.key} value={a.key}>
                  {a.name}
                </option>
              ))}
            </Select>
            <p className="text-xs text-gray-500 dark:text-gray-400">{t('admin.workflowActions.agentHelp')}</p>
          </div>
        )}

        {startsAsAgent && (
          <div className="space-y-1">
            <Select
              label={t('admin.workflowActions.agent')}
              value={form.start_agent}
              onChange={(e) => patch({ start_agent: e.target.value })}
              // Stays enabled: "No agent" is a valid choice without the options.
              error={optionsErrorText}
            >
              {startAgentChoices.map((a) => (
                <option key={a.key} value={a.key}>
                  {a.name}
                </option>
              ))}
            </Select>
            <p className="text-xs text-gray-500 dark:text-gray-400">{t('admin.workflowActions.startAgentHelp')}</p>
          </div>
        )}

        {actionTakesSkill(form.action_type) && (
          <div className="space-y-1">
            <Input
              label={t('admin.workflowActions.skillOptional')}
              value={form.skill_name}
              onChange={(e) => patch({ skill_name: e.target.value })}
              error={skillError}
              maxLength={64}
              autoCapitalize="none"
              autoCorrect="off"
              spellCheck={false}
              className="font-mono"
            />
            <p className="text-xs text-gray-500 dark:text-gray-400">
              {t(isRun ? 'admin.workflowActions.skillNameHelp' : 'admin.workflowActions.startSkillHelp')}
            </p>
          </div>
        )}

        {!isRun && (
          <div className="space-y-1">
            <Select
              label={t('admin.workflowActions.sessionPolicy')}
              value={form.session_policy}
              onChange={(e) => patch({ session_policy: e.target.value as SessionPolicy })}
            >
              {POLICIES_BY_TYPE[form.action_type].map((policy) => (
                <option key={policy} value={policy}>
                  {t(`admin.workflowActions.policies.${policy}`)}
                </option>
              ))}
            </Select>
            <p className="text-xs text-gray-500 dark:text-gray-400">
              {t(`admin.workflowActions.policyHelp.${form.session_policy}`)}
            </p>
          </div>
        )}

        <PromptEditor
          value={form.prompt}
          onChange={(prompt) => patch({ prompt })}
          actionType={form.action_type}
          contextFields={form.context_fields}
          showRequired={showRequired}
          runContentError={runContentText}
        />

        {!isRun && (
          <fieldset>
            <legend className="mb-1 text-sm font-medium text-gray-700 dark:text-gray-300">
              {t('admin.workflowActions.contextFields')}
            </legend>
            <div className="flex flex-wrap gap-x-4 gap-y-1">
              {CONTEXT_FIELDS.map((field) => (
                <label key={field} className="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
                  <input
                    type="checkbox"
                    checked={form.context_fields.includes(field)}
                    onChange={(e) => toggleField(field, e.target.checked)}
                    className="h-4 w-4 rounded border-gray-300 text-indigo-600 focus:ring-indigo-500"
                  />
                  {t(`admin.workflowActions.fields.${field}`)}
                </label>
              ))}
            </div>
            <p className="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {t('admin.workflowActions.contextFieldsHelp')}
            </p>
          </fieldset>
        )}

        {!isRun && (
          <div className="space-y-1">
            <div className="flex items-center gap-3">
              <Toggle
                enabled={form.post_output_as_comment && !postTaken}
                onChange={(v) => patch({ post_output_as_comment: v })}
                disabled={postTaken}
                label={t('admin.workflowActions.postOutputAsComment')}
              />
              <span className="text-sm text-gray-700 dark:text-gray-300">
                {t('admin.workflowActions.postOutputAsComment')}
              </span>
            </div>
            {postTaken && (
              <p className="text-xs text-gray-500 dark:text-gray-400">{t('admin.workflowActions.postOutputTaken')}</p>
            )}
          </div>
        )}
        {form.action_type === 'start_session' && (
          <div className="space-y-1">
            <div className="flex items-center gap-3">
              <Toggle
                enabled={form.allow_home_repo}
                onChange={(v) => patch({ allow_home_repo: v })}
                label={t('admin.workflowActions.allowHomeRepo')}
              />
              <span className="text-sm text-gray-700 dark:text-gray-300">
                {t('admin.workflowActions.allowHomeRepo')}
              </span>
            </div>
            <p className="text-xs text-gray-500 dark:text-gray-400">{t('admin.workflowActions.allowHomeRepoHint')}</p>
          </div>
        )}
        {form.action_type === 'start_session' && (
          <div className="space-y-1">
            <div className="flex items-center gap-3">
              <Toggle
                enabled={form.continue_branch}
                onChange={(v) => patch({ continue_branch: v })}
                label={t('admin.workflowActions.continueBranch')}
              />
              <span className="text-sm text-gray-700 dark:text-gray-300">
                {t('admin.workflowActions.continueBranch')}
              </span>
            </div>
            <p className="text-xs text-gray-500 dark:text-gray-400">{t('admin.workflowActions.continueBranchHint')}</p>
          </div>
        )}
        <div className="flex items-center gap-3">
          <Toggle
            enabled={form.enabled}
            onChange={(v) => patch({ enabled: v })}
            label={t('admin.workflowActions.enabled')}
          />
          <span className="text-sm text-gray-700 dark:text-gray-300">{t('admin.workflowActions.enabled')}</span>
        </div>

        {saveError && (
          <div
            role="alert"
            className="rounded-md border border-red-200 bg-red-50 p-3 text-sm text-red-700 dark:border-red-800 dark:bg-red-900/20 dark:text-red-300"
          >
            {saveError}
          </div>
        )}

        <div className="flex justify-end gap-3">
          <Button variant="secondary" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button onClick={save} disabled={pending}>
            {pending ? t('common.saving') : t('common.save')}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
