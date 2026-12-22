import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Check } from 'lucide-react'
import type { Project } from '@/api/projects'
import { Toggle } from '@/components/ui/Toggle'
import { useFlash } from '@/hooks/useFlash'
import { useUpdateProject } from '@/hooks/useProjects'
import { AGENT_WALL_KEYS, wallOn, wallPatch, type AgentWallKey } from '@/utils/agentWalls'
import { getLocalizedError } from '@/utils/apiError'

interface AgentWallsSectionProps {
  project: Project
  /** Whether the reader is the project's owner or an admin; anyone else only sees the switches. */
  canEdit: boolean
}

/** The project's "Agents need a person to" switches. Each one saves on its own as it is flipped. */
export function AgentWallsSection({ project, canEdit }: AgentWallsSectionProps) {
  const { t } = useTranslation()
  const headingId = useId()
  return (
    <section aria-labelledby={headingId} className="space-y-4">
      <h3 id={headingId} className="text-base font-semibold text-gray-900 dark:text-gray-100">
        {t('projects.settings.agentWalls.title')}
      </h3>
      {AGENT_WALL_KEYS.map((key) => (
        <AgentWallRow
          key={key}
          wall={key}
          projectKey={project.key}
          on={wallOn(project.agent_walls, key)}
          canEdit={canEdit}
        />
      ))}
    </section>
  )
}

interface AgentWallRowProps {
  wall: AgentWallKey
  projectKey: string
  on: boolean
  canEdit: boolean
}

function AgentWallRow({ wall, projectKey, on, canEdit }: AgentWallRowProps) {
  const { t } = useTranslation()
  const helpId = useId()
  // One mutation per row, so a row's check, error and pending state are its own.
  const updateMutation = useUpdateProject(projectKey)
  const [saved, flashSaved] = useFlash<true>()
  const [error, setError] = useState('')
  const label = t(`projects.settings.agentWalls.${wall}.label`)

  function save(next: boolean) {
    setError('')
    updateMutation.mutate(wallPatch(wall, next), {
      onSuccess: () => flashSaved(true),
      onError: (err) => setError(getLocalizedError(err, t, 'projects.settings.updateError')),
    })
  }

  return (
    <div className="flex items-start gap-3">
      <Toggle
        enabled={on}
        onChange={save}
        disabled={!canEdit || updateMutation.isPending}
        label={label}
        describedBy={helpId}
        testId={`agent-wall-${wall}`}
      />
      <div className="min-w-0">
        <div className="flex items-center gap-2">
          <span className="text-sm font-medium text-gray-900 dark:text-gray-100">{label}</span>
          {saved && <Check className="h-4 w-4 text-green-500 animate-[pulse_0.6s_ease-in-out_2]" />}
        </div>
        <p id={helpId} className="text-sm text-gray-500 dark:text-gray-400">
          {t(`projects.settings.agentWalls.${wall}.help`)}
        </p>
        {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}
      </div>
    </div>
  )
}
