import { useEffect, useState, type FormEvent, type MouseEvent } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ArrowLeft, Check } from 'lucide-react'
import type { AssistantAgentDetail, AssistantAgentOptions } from '@/api/assistantAgents'
import {
  AgentIconPicker,
  PlacePicker,
  SessionToolSetPicker,
  ToolSetPicker,
  UnattendedRulePicker,
} from '@/components/assistantAgents/AssistantAgentFields'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { Modal } from '@/components/ui/Modal'
import { Select } from '@/components/ui/Select'
import {
  useCreateAssistantAgent,
  useDeleteAssistantAgent,
  useResetAssistantAgentInstructions,
  useUpdateAssistantAgent,
} from '@/hooks/useAssistantAgentAdmin'
import { useDirtyGuard } from '@/hooks/useDirtyGuard'
import { getLocalizedError } from '@/utils/apiError'
import {
  agentCreateBody,
  agentPatch,
  draftFromAgent,
  draftProblems,
  draftsEqual,
  agentPlaces,
  effortOptions,
  instructionsMaxBytes,
  newAgentDraft,
  permissionModes,
  sessionToolSets,
  suggestAgentKey,
  withPlace,
  type AgentDraft,
  type AgentPlace,
  type DraftProblem,
} from '@/utils/assistantAgents'
import { utf8Bytes } from '@/utils/assistantSkills'
import { ASSISTANT_EFFORTS, effortDefaultLabel } from '@/utils/assistantModel'

const LIST_PATH = '/admin/assistant-agents'
const SAVED_MS = 2000

const labelClass = 'block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1'
const hintClass = 'mt-1 text-xs text-gray-500 dark:text-gray-400'

/**
 * The agent form: creates an agent (`agent` null) or edits one. It keeps the
 * draft against a baseline that only a server answer moves, so a refused save
 * keeps what was typed and stays dirty. Model and effort default to the
 * agents' default (`defaultModel`, `defaultEffort`: the Features card's
 * settings, else the runner's), shown as on that card.
 */
export function AssistantAgentEditor({
  agent,
  options,
  defaultModel,
  defaultEffort,
}: {
  agent: AssistantAgentDetail | null
  options: AssistantAgentOptions
  defaultModel?: string
  defaultEffort?: string
}) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const creating = agent === null
  const [current, setCurrent] = useState(agent)
  const [baseline, setBaseline] = useState<AgentDraft>(() => (agent ? draftFromAgent(agent) : newAgentDraft(options, 'chat')))
  const [draft, setDraft] = useState<AgentDraft>(baseline)
  const [keyTouched, setKeyTouched] = useState(false)
  const [showErrors, setShowErrors] = useState(false)
  const [saveError, setSaveError] = useState<string | null>(null)
  // The saved check shows while this is not 0. A count, not a flag: each save bumps it, so a second save
  // restarts the check's timer.
  const [savedCount, setSavedCount] = useState(0)
  const [confirmReset, setConfirmReset] = useState(false)
  const [resetError, setResetError] = useState<string | null>(null)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [deleteError, setDeleteError] = useState<string | null>(null)

  const create = useCreateAssistantAgent()
  const update = useUpdateAssistantAgent()
  const reset = useResetAssistantAgentInstructions()
  const remove = useDeleteAssistantAgent()

  const dirty = !draftsEqual(draft, baseline)
  const { guard, modal: discardModal } = useDirtyGuard(dirty)

  useEffect(() => {
    if (savedCount === 0) return
    const timer = setTimeout(() => setSavedCount(0), SAVED_MS)
    return () => clearTimeout(timer)
  }, [savedCount])

  const builtin = current?.builtin ?? false
  const session = draft.place === 'session'
  const maxBytes = instructionsMaxBytes(options, draft.place)
  const problems = draftProblems(draft, {
    creating,
    maxBytes: options.instructions_max_bytes,
    sessionMaxBytes: instructionsMaxBytes(options, 'session'),
  })
  const shown = (p: DraftProblem | undefined) => (showErrors && p ? t(p.key, p.params) : undefined)
  const bytes = utf8Bytes(draft.instructions)
  const pending = create.isPending || update.isPending

  const set = <K extends keyof AgentDraft>(field: K, value: AgentDraft[K]) => setDraft((d) => ({ ...d, [field]: value }))
  // The place's own fields start over; on a new agent the baseline moves with them, so choosing a place is no edit.
  const setPlace = (place: AgentPlace) => {
    setBaseline((b) => withPlace(b, place, options))
    setDraft((d) => withPlace(d, place, options))
  }
  const setName = (name: string) =>
    setDraft((d) => ({ ...d, name, key: creating && !keyTouched ? suggestAgentKey(name) : d.key }))

  // Links inside the page ask before they drop a draft (docs/claude/unsaved-changes-guard.md).
  const guardLinkClick = (e: MouseEvent) => {
    if (!dirty || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
    const a = (e.target as Element).closest?.('a[href]') as HTMLAnchorElement | null
    if (!a || a.target === '_blank' || a.hasAttribute('download') || a.origin !== window.location.origin) return
    e.preventDefault()
    guard(() => navigate(a.pathname + a.search + a.hash))
  }

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setShowErrors(true)
    setSaveError(null)
    if (Object.keys(problems).length > 0) return
    try {
      if (creating) {
        await create.mutateAsync(agentCreateBody(draft))
        navigate(LIST_PATH) // saved: nothing left to guard
        return
      }
      const res = await update.mutateAsync({ key: baseline.key, patch: agentPatch(baseline, draft, builtin) })
      const next = draftFromAgent(res)
      setCurrent(res)
      setBaseline(next)
      setDraft(next)
      setShowErrors(false)
      setSavedCount((n) => n + 1)
    } catch (err) {
      setSaveError(getLocalizedError(err, t, 'assistantAgents.form.saveFailed'))
    }
  }

  const defaultText = current?.default_instructions
  const showReset =
    builtin && defaultText !== undefined && (!current?.instructions_default || draft.instructions !== defaultText)
  const onReset = () => {
    if (current?.instructions_default) {
      if (defaultText !== undefined) set('instructions', defaultText) // only the draft differs: no request
      return
    }
    setResetError(null)
    setConfirmReset(true)
  }
  const doReset = async () => {
    try {
      const res = await reset.mutateAsync(baseline.key)
      setCurrent(res)
      setBaseline((b) => ({ ...b, instructions: res.instructions }))
      setDraft((d) => ({ ...d, instructions: res.instructions }))
      setConfirmReset(false)
    } catch (err) {
      setResetError(getLocalizedError(err, t, 'assistantAgents.reset.failed'))
    }
  }

  const doDelete = async () => {
    setDeleteError(null)
    try {
      await remove.mutateAsync(baseline.key)
      navigate(LIST_PATH) // gone: nothing left to guard
    } catch (err) {
      setDeleteError(getLocalizedError(err, t, 'assistantAgents.delete.failed'))
    }
  }

  const places = agentPlaces(options)
  // A session agent's unset effort is loom's to settle, not the chat default the Features card sets.
  const effortLabel = effortDefaultLabel(session ? undefined : defaultEffort)
  const name = current?.name ?? ''

  return (
    <div className="max-w-3xl mx-auto space-y-6" onClickCapture={guardLinkClick}>
      {discardModal}
      <div className="sticky-page-header [--page-header-gap:1.5rem]">
        <Link
          to={LIST_PATH}
          aria-label={t('assistantAgents.form.back')}
          className="inline-flex items-center gap-1 text-sm text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200"
        >
          <ArrowLeft className="h-4 w-4" aria-hidden="true" />
          {t('admin.sidebar.assistantAgents')}
        </Link>
        <div className="mt-1 flex items-center gap-2">
          <h2 className="text-xl font-semibold text-gray-900 dark:text-gray-100">
            {creating ? t('assistantAgents.form.newTitle') : name}
          </h2>
          {builtin && <Badge color="indigo">{t('assistantAgents.builtin')}</Badge>}
        </div>
      </div>

      <form className="space-y-6" onSubmit={submit} noValidate>
        {(!creating || places.length > 1) && (
          <PlacePicker places={places} value={draft.place} onChange={creating ? setPlace : undefined} />
        )}
        <Input
          id="agent-name"
          label={t('assistantAgents.form.name')}
          value={draft.name}
          onChange={(e) => setName(e.target.value)}
          error={shown(problems.name)}
        />
        {creating ? (
          <div>
            <Input
              id="agent-key"
              label={t('assistantAgents.form.key')}
              className="font-mono"
              value={draft.key}
              autoCapitalize="none"
              autoCorrect="off"
              spellCheck={false}
              onChange={(e) => {
                setKeyTouched(true)
                set('key', e.target.value)
              }}
              error={shown(problems.key)}
              aria-describedby="agent-key-hint"
            />
            <p id="agent-key-hint" className={hintClass}>
              {t('assistantAgents.form.keyHint')}
            </p>
          </div>
        ) : (
          <Input id="agent-key" label={t('assistantAgents.form.key')} className="font-mono" value={draft.key} readOnly />
        )}
        <div>
          <Input
            id="agent-description"
            label={t('assistantAgents.form.description')}
            value={draft.description}
            onChange={(e) => set('description', e.target.value)}
            error={shown(problems.description)}
            aria-describedby="agent-description-hint"
          />
          <p id="agent-description-hint" className={hintClass}>
            {t('assistantAgents.form.descriptionHint')}
          </p>
        </div>
        <AgentIconPicker icons={options.icons} value={draft.icon} onChange={(icon) => set('icon', icon)} />

        <div>
          <div className="flex items-end justify-between gap-2">
            <label htmlFor="agent-instructions" className={labelClass}>
              {t('assistantAgents.form.instructions')}
            </label>
            {showReset && (
              <Button type="button" variant="ghost" size="sm" onClick={onReset}>
                {t('assistantAgents.form.resetToDefault')}
              </Button>
            )}
          </div>
          <textarea
            id="agent-instructions"
            value={draft.instructions}
            onChange={(e) => set('instructions', e.target.value)}
            rows={16}
            aria-describedby="agent-instructions-counter agent-instructions-note"
            className={`block w-full rounded-md border px-3 py-2 font-mono text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500 dark:bg-gray-800 dark:text-gray-100 ${
              shown(problems.instructions) ? 'border-red-300' : 'border-gray-300 dark:border-gray-600'
            }`}
          />
          <div className="mt-1 flex items-start justify-between gap-3">
            <p className="text-sm text-red-600 dark:text-red-400">{shown(problems.instructions)}</p>
            <p
              id="agent-instructions-counter"
              className={`shrink-0 text-xs ${bytes > maxBytes ? 'text-red-600 dark:text-red-400' : 'text-gray-500 dark:text-gray-400'}`}
            >
              {t('assistantAgents.form.instructionsCounter', { used: bytes, max: maxBytes })}
            </p>
          </div>
          <p id="agent-instructions-note" className={hintClass}>
            {t(session ? 'assistantAgents.form.sessionInstructionsNote' : 'assistantAgents.form.instructionsNewChats')}
          </p>
        </div>

        {session ? (
          <SessionToolSetPicker
            sets={sessionToolSets(options)}
            value={draft.tool_set}
            onChange={(name) => set('tool_set', name)}
          />
        ) : (
          <>
            <ToolSetPicker
              sets={options.tool_sets}
              value={draft.tool_set}
              onChange={(name) => set('tool_set', name)}
              builtin={builtin}
              changedNote={!creating && draft.tool_set !== baseline.tool_set ? t('assistantAgents.form.toolSetChanged') : undefined}
            />
            <UnattendedRulePicker
              rules={options.unattended_rules}
              value={draft.unattended_rule}
              onChange={(rule) => set('unattended_rule', rule)}
              builtin={builtin}
            />
          </>
        )}

        <div>
          <div className="flex flex-wrap items-end gap-4">
            <div className="w-48">
              <Select
                id="agent-effort"
                label={t('assistantAgents.form.effort')}
                value={draft.effort}
                onChange={(e) => set('effort', e.target.value)}
              >
                <option value="">{'params' in effortLabel ? t(effortLabel.key, effortLabel.params) : t(effortLabel.key)}</option>
                {effortOptions(ASSISTANT_EFFORTS, draft.effort).map((level) => (
                  <option key={level} value={level}>
                    {level}
                  </option>
                ))}
              </Select>
            </div>
            <div className="w-64">
              <Input
                id="agent-model"
                label={t('assistantAgents.form.model')}
                placeholder={session ? undefined : defaultModel}
                value={draft.model}
                autoCapitalize="none"
                autoCorrect="off"
                spellCheck={false}
                onChange={(e) => set('model', e.target.value)}
              />
            </div>
          </div>
          <p className={hintClass}>{t(session ? 'assistantAgents.form.sessionModelHint' : 'assistantAgents.form.modelHint')}</p>
        </div>

        {session && (
          <div>
            <div className="flex flex-wrap items-start gap-4">
              <div className="w-64">
                <Input
                  id="agent-account"
                  label={t('assistantAgents.form.account')}
                  placeholder={t('assistantAgents.form.accountPlaceholder')}
                  value={draft.account}
                  autoCapitalize="none"
                  autoCorrect="off"
                  spellCheck={false}
                  onChange={(e) => set('account', e.target.value)}
                  error={shown(problems.account)}
                />
              </div>
              <div className="w-64">
                <Select
                  id="agent-permission-mode"
                  label={t('assistantAgents.form.permissionMode')}
                  aria-describedby="agent-permission-mode-note"
                  value={draft.permission_mode}
                  onChange={(e) => set('permission_mode', e.target.value)}
                >
                  <option value="">{t('assistantAgents.form.permissionModeDefault')}</option>
                  {/* a mode a newer loom stored and this list lacks stays selectable, as an effort does */}
                  {effortOptions(permissionModes(options), draft.permission_mode).map((mode) => (
                    <option key={mode} value={mode}>
                      {mode}
                    </option>
                  ))}
                </Select>
              </div>
            </div>
            <p id="agent-permission-mode-note" className={hintClass}>
              {t('assistantAgents.form.permissionModeNote')}
            </p>
          </div>
        )}

        <div className="flex items-center gap-3">
          <Button type="submit" disabled={pending || (!creating && !dirty)}>
            {creating ? t('assistantAgents.form.create') : t('common.save')}
          </Button>
          {savedCount > 0 && (
            <span role="status" aria-label={t('common.saved')}>
              <Check className="h-4 w-4 text-green-500" aria-hidden="true" />
            </span>
          )}
          {saveError && (
            <p role="alert" className="text-sm text-red-600 dark:text-red-400">
              {saveError}
            </p>
          )}
        </div>
      </form>

      {!creating && !builtin && (
        <div className="border border-red-300 dark:border-red-800 rounded-lg">
          <div className="px-4 py-3 border-b border-red-300 dark:border-red-800">
            <h3 className="text-base font-semibold text-red-600">{t('assistantAgents.danger.title')}</h3>
          </div>
          <div className="p-4 flex items-center justify-between gap-4">
            <div>
              <p className="text-sm font-medium text-gray-900 dark:text-gray-100">{t('assistantAgents.delete.heading')}</p>
              <p className="text-sm text-gray-500 dark:text-gray-400">{t(session ? 'assistantAgents.delete.warningSession' : 'assistantAgents.delete.warning')}</p>
            </div>
            <Button
              variant="danger"
              size="sm"
              className="shrink-0"
              onClick={() => {
                setDeleteError(null)
                setConfirmDelete(true)
              }}
            >
              {t('assistantAgents.delete.button')}
            </Button>
          </div>
        </div>
      )}

      <Modal open={confirmReset} onClose={() => setConfirmReset(false)} title={t('assistantAgents.reset.title')}>
        <div className="space-y-4">
          <p className="text-sm text-gray-700 dark:text-gray-300">{t('assistantAgents.reset.body', { name })}</p>
          {resetError && (
            <p role="alert" className="text-sm text-red-600 dark:text-red-400">
              {resetError}
            </p>
          )}
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setConfirmReset(false)}>
              {t('common.cancel')}
            </Button>
            <Button variant="danger" disabled={reset.isPending} onClick={doReset}>
              {t('assistantAgents.reset.confirm')}
            </Button>
          </div>
        </div>
      </Modal>

      <Modal open={confirmDelete} onClose={() => setConfirmDelete(false)} title={t('assistantAgents.delete.title', { name })}>
        <div className="space-y-4">
          <p className="text-sm text-gray-700 dark:text-gray-300">{t(session ? 'assistantAgents.delete.warningSession' : 'assistantAgents.delete.warning')}</p>
          {deleteError && (
            <p role="alert" className="text-sm text-red-600 dark:text-red-400">
              {deleteError}
            </p>
          )}
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setConfirmDelete(false)}>
              {t('common.cancel')}
            </Button>
            <Button variant="danger" disabled={remove.isPending} onClick={doDelete}>
              {remove.isPending ? t('common.deleting') : t('common.delete')}
            </Button>
          </div>
        </div>
      </Modal>
    </div>
  )
}
