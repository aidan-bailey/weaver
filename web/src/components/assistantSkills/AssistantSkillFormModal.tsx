import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Modal } from '@/components/ui/Modal'
import { Input } from '@/components/ui/Input'
import { Button } from '@/components/ui/Button'
import type { AssistantSkill, AssistantSkillInput, SkillScopeRef } from '@/api/assistantSkills'
import { useCreateAssistantSkill, useUpdateAssistantSkill } from '@/hooks/useAssistantSkills'
import { SKILL_MAX_BODY_BYTES, skillFormErrors, utf8Bytes } from '@/utils/assistantSkills'
import { getLocalizedError } from '@/utils/apiError'

interface AssistantSkillFormModalProps {
  scopeRef: SkillScopeRef
  /** The skill to edit, or null to create one. */
  skill: AssistantSkill | null
  onClose: () => void
}

export function AssistantSkillFormModal({ scopeRef, skill, onClose }: AssistantSkillFormModalProps) {
  const { t } = useTranslation()
  const [initial] = useState<AssistantSkillInput>(() => ({
    name: skill?.name ?? '',
    description: skill?.description ?? '',
    body: skill?.body ?? '',
  }))
  const [form, setForm] = useState<AssistantSkillInput>(initial)
  const [showErrors, setShowErrors] = useState(false)
  const [saveError, setSaveError] = useState<string | null>(null)
  const create = useCreateAssistantSkill(scopeRef)
  const update = useUpdateAssistantSkill()
  const pending = create.isPending || update.isPending

  const dirty = form.name !== initial.name || form.description !== initial.description || form.body !== initial.body
  const clientErrors = skillFormErrors(form)
  const fieldError = (key: string | undefined) =>
    showErrors && key ? t(key, { max: SKILL_MAX_BODY_BYTES }) : undefined
  const bytes = utf8Bytes(form.body)

  function save() {
    setShowErrors(true)
    setSaveError(null)
    if (Object.keys(clientErrors).length > 0) return
    const callbacks = {
      onSuccess: () => onClose(),
      onError: (err: unknown) => setSaveError(getLocalizedError(err, t, 'assistantSkills.form.saveFailed')),
    }
    if (skill) {
      // Send only what changed, so an unchanged name can't collide with itself.
      const patch: Partial<AssistantSkillInput> = {}
      if (form.name !== initial.name) patch.name = form.name
      if (form.description !== initial.description) patch.description = form.description
      if (form.body !== initial.body) patch.body = form.body
      if (!dirty) {
        onClose()
        return
      }
      update.mutate({ id: skill.id, patch }, callbacks)
    } else {
      create.mutate(form, callbacks)
    }
  }

  return (
    <Modal
      open
      onClose={onClose}
      dismissable={!dirty}
      title={skill ? t('assistantSkills.form.editTitle') : t('assistantSkills.form.createTitle')}
      className="!max-w-2xl"
    >
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault()
          save()
        }}
      >
        <div>
          <Input
            label={t('assistantSkills.form.name')}
            requiredMarker
            value={form.name}
            autoCapitalize="none"
            autoCorrect="off"
            spellCheck={false}
            onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))}
            error={fieldError(clientErrors.name)}
            autoFocus
          />
          <p className="mt-1 text-xs text-gray-500 dark:text-gray-400">{t('assistantSkills.form.nameHint')}</p>
        </div>
        <Input
          label={t('assistantSkills.form.description')}
          requiredMarker
          value={form.description}
          onChange={(e) => setForm((f) => ({ ...f, description: e.target.value }))}
          error={fieldError(clientErrors.description)}
        />
        <div>
          <label htmlFor="assistant-skill-body" className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">
            {t('assistantSkills.form.body')}
            <span className="text-red-500" aria-hidden="true"> *</span>
          </label>
          <textarea
            id="assistant-skill-body"
            value={form.body}
            onChange={(e) => setForm((f) => ({ ...f, body: e.target.value }))}
            rows={10}
            aria-describedby="assistant-skill-body-counter"
            className={`block w-full rounded-md border px-3 py-2 font-mono text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500 dark:bg-gray-800 dark:text-gray-100 ${
              clientErrors.body && showErrors ? 'border-red-300' : 'border-gray-300 dark:border-gray-600'
            }`}
          />
          <div className="mt-1 flex items-start justify-between gap-3">
            <p className="text-sm text-red-600 dark:text-red-400">{fieldError(clientErrors.body)}</p>
            <p
              id="assistant-skill-body-counter"
              className={`shrink-0 text-xs ${
                bytes > SKILL_MAX_BODY_BYTES ? 'text-red-600 dark:text-red-400' : 'text-gray-500 dark:text-gray-400'
              }`}
            >
              {t('assistantSkills.form.bodyCounter', { used: bytes, max: SKILL_MAX_BODY_BYTES })}
            </p>
          </div>
        </div>
        {saveError && (
          <p role="alert" className="text-sm text-red-600 dark:text-red-400">
            {saveError}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button type="submit" disabled={pending}>
            {skill ? t('common.save') : t('common.create')}
          </Button>
        </div>
      </form>
    </Modal>
  )
}
