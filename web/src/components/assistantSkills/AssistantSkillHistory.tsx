import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ArrowLeft } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { MemoryDiffView } from '@/components/repositories/memories/MemoryDiffView'
import { MemoryTime } from '@/components/repositories/memories/MemoryTime'
import type { AssistantSkill, AssistantSkillVersion, SkillScopeRef } from '@/api/assistantSkills'
import {
  useAssistantSkillVersion,
  useAssistantSkillVersions,
  useRestoreAssistantSkill,
} from '@/hooks/useAssistantSkills'
import { previousVersion } from '@/utils/assistantSkills'
import { getLocalizedError } from '@/utils/apiError'

type Panel = { kind: 'view'; version: number } | { kind: 'compare'; left: number; right: number }

interface AssistantSkillHistoryProps {
  scopeRef: SkillScopeRef
  skill: AssistantSkill
  canManage: boolean
  onBack: () => void
}

function ViewPanel({ skillId, version }: { skillId: string; version: number }) {
  const { t } = useTranslation()
  const { data, isLoading, isError } = useAssistantSkillVersion(skillId, version)
  return (
    <section aria-label={t('assistantSkills.history.content', { version })} className="space-y-2">
      {isLoading && <Spinner />}
      {isError && <p className="text-sm text-red-600 dark:text-red-400">{t('assistantSkills.history.versionFailed')}</p>}
      {data && (
        <>
          <p className="text-sm text-gray-700 dark:text-gray-300">
            <span className="font-mono">/{data.name}</span>
            {' - '}
            {data.description}
          </p>
          <pre className="max-h-96 overflow-auto whitespace-pre-wrap break-words rounded-lg border border-gray-200 bg-gray-50 p-3 font-mono text-xs text-gray-800 dark:border-gray-700 dark:bg-gray-800/60 dark:text-gray-200">
            {data.body}
          </pre>
        </>
      )}
    </section>
  )
}

function ComparePanel({
  skillId,
  versions,
  left,
  right,
  onChange,
}: {
  skillId: string
  versions: AssistantSkillVersion[]
  left: number
  right: number
  onChange: (left: number, right: number) => void
}) {
  const { t } = useTranslation()
  const a = useAssistantSkillVersion(skillId, left)
  const b = useAssistantSkillVersion(skillId, right)
  const options = versions.map((v) => (
    <option key={v.version} value={v.version}>
      {t('assistantSkills.version', { version: v.version })}
    </option>
  ))
  return (
    <section aria-label={t('assistantSkills.history.changes')} className="space-y-3">
      <div className="flex gap-3">
        <div className="flex-1">
          <Select label={t('assistantSkills.history.from')} value={left} onChange={(e) => onChange(Number(e.target.value), right)}>
            {options}
          </Select>
        </div>
        <div className="flex-1">
          <Select label={t('assistantSkills.history.to')} value={right} onChange={(e) => onChange(left, Number(e.target.value))}>
            {options}
          </Select>
        </div>
      </div>
      {(a.isLoading || b.isLoading) && <Spinner />}
      {(a.isError || b.isError) && (
        <p className="text-sm text-red-600 dark:text-red-400">{t('assistantSkills.history.versionFailed')}</p>
      )}
      {a.data && b.data && (
        <div className="space-y-2">
          {a.data.name !== b.data.name && (
            <p className="text-sm text-gray-700 dark:text-gray-300">
              {t('assistantSkills.history.nameChanged', { from: a.data.name, to: b.data.name })}
            </p>
          )}
          {a.data.description !== b.data.description && (
            <p className="text-sm text-gray-700 dark:text-gray-300">
              {t('assistantSkills.history.descriptionChanged', { from: a.data.description, to: b.data.description })}
            </p>
          )}
          <MemoryDiffView key={`${left}-${right}`} oldText={a.data.body ?? ''} newText={b.data.body ?? ''} />
        </div>
      )}
    </section>
  )
}

export function AssistantSkillHistory({ scopeRef, skill, canManage, onBack }: AssistantSkillHistoryProps) {
  const { t } = useTranslation()
  const { data, isLoading, isError } = useAssistantSkillVersions(skill.id)
  const restore = useRestoreAssistantSkill(scopeRef)
  const [panel, setPanel] = useState<Panel | null>(null)
  const [restoreTarget, setRestoreTarget] = useState<number | null>(null)
  const [restoreError, setRestoreError] = useState<string | null>(null)
  const versions = data ?? []

  function confirmRestore() {
    if (restoreTarget === null) return
    setRestoreError(null)
    restore.mutate(
      { id: skill.id, version: restoreTarget },
      {
        onSuccess: () => setRestoreTarget(null),
        onError: (err) => setRestoreError(getLocalizedError(err, t, 'assistantSkills.history.restoreFailed')),
      },
    )
  }

  return (
    <div className="space-y-4">
      <div className="flex items-center gap-3">
        <Button variant="ghost" size="sm" onClick={onBack}>
          <ArrowLeft className="mr-1 h-4 w-4" aria-hidden="true" />
          {t('assistantSkills.history.back')}
        </Button>
        <h3 className="min-w-0 truncate text-base font-semibold text-gray-900 dark:text-gray-100">
          {t('assistantSkills.history.title', { name: skill.name })}
        </h3>
      </div>

      {isLoading && <Spinner />}
      {isError && <p className="text-sm text-red-600 dark:text-red-400">{t('assistantSkills.history.loadFailed')}</p>}

      {data && (
        <ul
          aria-label={t('assistantSkills.history.versions')}
          className="divide-y divide-gray-200 rounded-lg border border-gray-200 dark:divide-gray-700 dark:border-gray-700"
        >
          {versions.map((v, i) => {
            const previous = previousVersion(versions, v.version)
            return (
              <li key={v.version} className="flex flex-wrap items-center gap-3 px-4 py-3">
                <div className="min-w-0 flex-1">
                  <p className="text-sm font-medium text-gray-900 dark:text-gray-100">
                    {t('assistantSkills.version', { version: v.version })}
                    {i === 0 && (
                      <span className="ml-2 text-xs font-normal text-gray-500 dark:text-gray-400">
                        {t('assistantSkills.history.current')}
                      </span>
                    )}
                    {v.restored_from !== null && (
                      <span className="ml-2 text-xs font-normal text-gray-500 dark:text-gray-400">
                        {t('assistantSkills.history.restoredFrom', { version: v.restored_from })}
                      </span>
                    )}
                  </p>
                  <p className="text-xs text-gray-500 dark:text-gray-400">
                    {v.edited_by_name ?? t('assistantSkills.weaver')} · <MemoryTime iso={v.edited_at} />
                  </p>
                </div>
                <div className="flex gap-2">
                  <Button variant="secondary" size="sm" onClick={() => setPanel({ kind: 'view', version: v.version })}>
                    {t('assistantSkills.history.view')}
                  </Button>
                  {previous !== null && (
                    <Button
                      variant="secondary"
                      size="sm"
                      onClick={() => setPanel({ kind: 'compare', left: previous, right: v.version })}
                    >
                      {t('assistantSkills.history.compare')}
                    </Button>
                  )}
                  {canManage && i > 0 && (
                    <Button
                      variant="secondary"
                      size="sm"
                      onClick={() => {
                        setRestoreError(null)
                        setRestoreTarget(v.version)
                      }}
                    >
                      {t('assistantSkills.history.restore')}
                    </Button>
                  )}
                </div>
              </li>
            )
          })}
        </ul>
      )}

      {panel?.kind === 'view' && <ViewPanel key={panel.version} skillId={skill.id} version={panel.version} />}
      {panel?.kind === 'compare' && (
        <ComparePanel
          skillId={skill.id}
          versions={versions}
          left={panel.left}
          right={panel.right}
          onChange={(left, right) => setPanel({ kind: 'compare', left, right })}
        />
      )}

      <Modal
        open={restoreTarget !== null}
        onClose={() => setRestoreTarget(null)}
        title={t('assistantSkills.history.restoreTitle', { version: restoreTarget ?? 0 })}
      >
        <div className="space-y-4">
          <p className="text-sm text-gray-600 dark:text-gray-300">
            {t('assistantSkills.history.restoreBody', { version: restoreTarget ?? 0, name: skill.name })}
          </p>
          {restoreError && (
            <p role="alert" className="text-sm text-red-600 dark:text-red-400">
              {restoreError}
            </p>
          )}
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setRestoreTarget(null)}>
              {t('common.cancel')}
            </Button>
            <Button onClick={confirmRestore} disabled={restore.isPending}>
              {t('assistantSkills.history.restoreConfirm')}
            </Button>
          </div>
        </div>
      </Modal>
    </div>
  )
}
