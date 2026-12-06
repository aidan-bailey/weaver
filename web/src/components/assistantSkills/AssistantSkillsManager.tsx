import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Plus } from 'lucide-react'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { MemoryTime } from '@/components/repositories/memories/MemoryTime'
import type { AssistantSkill, SkillScopeRef } from '@/api/assistantSkills'
import { useAssistantSkills, useDeleteAssistantSkill } from '@/hooks/useAssistantSkills'
import { getLocalizedError } from '@/utils/apiError'
import { AssistantSkillFormModal } from './AssistantSkillFormModal'
import { AssistantSkillHistory } from './AssistantSkillHistory'

interface AssistantSkillsManagerProps {
  scopeRef: SkillScopeRef
  /** Whether the viewer may create, edit, delete and restore. */
  canManage: boolean
}

/** The skills of one scope: list, create, edit, delete, and each skill's version history. */
export function AssistantSkillsManager({ scopeRef, canManage }: AssistantSkillsManagerProps) {
  const { t } = useTranslation()
  const { data: skills, isLoading, isError } = useAssistantSkills(scopeRef)
  const remove = useDeleteAssistantSkill(scopeRef)
  // `editing` is null when closed, `{ skill: null }` for New.
  const [editing, setEditing] = useState<{ skill: AssistantSkill | null } | null>(null)
  const [historyId, setHistoryId] = useState<string | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<AssistantSkill | null>(null)
  const [deleteError, setDeleteError] = useState<string | null>(null)

  const historySkill = historyId ? skills?.find((s) => s.id === historyId) : undefined

  function confirmDelete() {
    if (!deleteTarget) return
    setDeleteError(null)
    remove.mutate(deleteTarget.id, {
      onSuccess: () => setDeleteTarget(null),
      onError: (err) => setDeleteError(getLocalizedError(err, t, 'assistantSkills.delete.failed')),
    })
  }

  if (historySkill) {
    return (
      <AssistantSkillHistory
        scopeRef={scopeRef}
        skill={historySkill}
        canManage={canManage}
        onBack={() => setHistoryId(null)}
      />
    )
  }

  return (
    <div className="space-y-4">
      <div className="flex items-start justify-between gap-4">
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('assistantSkills.intro')}</p>
        {canManage && (
          <Button className="shrink-0" onClick={() => setEditing({ skill: null })}>
            <Plus className="mr-1 h-4 w-4" aria-hidden="true" />
            {t('assistantSkills.new')}
          </Button>
        )}
      </div>

      {isLoading && <Spinner />}
      {isError && <p className="text-sm text-red-600 dark:text-red-400">{t('assistantSkills.loadFailed')}</p>}
      {skills && skills.length === 0 && (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('assistantSkills.empty')}</p>
      )}

      {skills && skills.length > 0 && (
        <ul
          aria-label={t('assistantSkills.list')}
          className="divide-y divide-gray-200 rounded-lg border border-gray-200 dark:divide-gray-700 dark:border-gray-700"
        >
          {skills.map((skill) => (
            <li key={skill.id} className="flex flex-wrap items-center gap-3 px-4 py-3">
              <div className="min-w-0 flex-1">
                <p className="flex items-center gap-2 text-sm font-medium text-gray-900 dark:text-gray-100">
                  <span className="truncate font-mono">/{skill.name}</span>
                  <Badge>{t('assistantSkills.version', { version: skill.version })}</Badge>
                </p>
                <p className="text-sm text-gray-600 dark:text-gray-300">{skill.description}</p>
                <p className="text-xs text-gray-500 dark:text-gray-400">
                  {t('assistantSkills.editedBy', { name: skill.updated_by_name ?? t('assistantSkills.weaver') })}
                  {' · '}
                  <MemoryTime iso={skill.updated_at} />
                </p>
              </div>
              <div className="flex gap-2">
                {canManage && (
                  <Button variant="secondary" size="sm" onClick={() => setEditing({ skill })}>
                    {t('common.edit')}
                  </Button>
                )}
                <Button variant="secondary" size="sm" onClick={() => setHistoryId(skill.id)}>
                  {t('assistantSkills.history.button')}
                </Button>
                {canManage && (
                  <Button
                    variant="secondary"
                    size="sm"
                    onClick={() => {
                      setDeleteError(null)
                      setDeleteTarget(skill)
                    }}
                  >
                    {t('common.delete')}
                  </Button>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}

      {editing && (
        <AssistantSkillFormModal
          key={editing.skill?.id ?? 'new'}
          scopeRef={scopeRef}
          skill={editing.skill}
          onClose={() => setEditing(null)}
        />
      )}

      <Modal open={deleteTarget !== null} onClose={() => setDeleteTarget(null)} title={t('assistantSkills.delete.title')}>
        <div className="space-y-4">
          <p className="text-sm text-gray-600 dark:text-gray-300">
            {t('assistantSkills.delete.body', { name: deleteTarget?.name ?? '' })}
          </p>
          {deleteError && (
            <p role="alert" className="text-sm text-red-600 dark:text-red-400">
              {deleteError}
            </p>
          )}
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setDeleteTarget(null)}>
              {t('common.cancel')}
            </Button>
            <Button variant="danger" onClick={confirmDelete} disabled={remove.isPending}>
              {t('common.delete')}
            </Button>
          </div>
        </div>
      </Modal>
    </div>
  )
}
