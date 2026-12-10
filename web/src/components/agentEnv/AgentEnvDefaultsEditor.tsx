import { useEffect, useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Check } from 'lucide-react'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { useAgentEnvDefaults, useSetAgentEnvDefaults } from '@/hooks/useAgentEnv'
import { getLocalizedError } from '@/utils/apiError'
import { defaultsRows, sameNames, sortedToggle, type DefaultsRow } from '@/utils/agentEnv'

interface AgentEnvDefaultsEditorProps {
  slug: string
  repositoryId: string
  /** The repository's name, for the heading. */
  name: string
  /** The names of the variables the repository defines itself. */
  ownNames: string[]
  /** Called with whether the checklist differs from what was saved; pass a stable function. */
  onDirtyChange?: (dirty: boolean) => void
}

const SAVED_MS = 2000

/** The checklist of variables a repository's agents are given by default. */
export function AgentEnvDefaultsEditor({ slug, repositoryId, name, ownNames, onDirtyChange }: AgentEnvDefaultsEditorProps) {
  const { t } = useTranslation()
  const headingId = useId()
  const { data, isLoading, isError } = useAgentEnvDefaults(slug, repositoryId)
  const save = useSetAgentEnvDefaults(slug, repositoryId)
  // The edited names; null while the checklist shows what was saved.
  const [draft, setDraft] = useState<string[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [saved, setSaved] = useState(false)
  const savedTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)

  const stored = data?.names ?? []
  const names = draft ?? stored
  const dirty = draft !== null && !sameNames(draft, stored)

  useEffect(() => {
    onDirtyChange?.(dirty)
    return () => onDirtyChange?.(false)
  }, [dirty, onDirtyChange])
  useEffect(() => () => clearTimeout(savedTimer.current), [])

  function toggle(rowName: string) {
    setSaved(false)
    setDraft(sortedToggle(names, rowName))
  }

  async function submit() {
    setError(null)
    try {
      await save.mutateAsync([...names].sort())
      setDraft(null)
      setSaved(true)
      clearTimeout(savedTimer.current)
      savedTimer.current = setTimeout(() => setSaved(false), SAVED_MS)
    } catch (err) {
      setError(getLocalizedError(err, t, 'agentEnv.defaults.saveFailed'))
    }
  }

  function ownerText(owner: DefaultsRow['owners'][number]): string {
    switch (owner.owner) {
      case 'namespace':
        return t('agentEnv.owner.namespace')
      case 'project':
        return t('agentEnv.owner.project', { key: owner.projectKey ?? '' })
      case 'repository':
        return t('agentEnv.owner.repository')
    }
  }

  // A stored name nothing defines stays listed, ticked, until its Remove is pressed.
  const rows = data
    ? defaultsRows(data.candidates, stored, ownNames).filter((row) => !row.missing || names.includes(row.name))
    : []

  return (
    <section aria-labelledby={headingId} className="space-y-3">
      <div>
        <h4 id={headingId} className="text-base font-semibold text-gray-900 dark:text-gray-100">
          {t('agentEnv.defaults.title', { name })}
        </h4>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('agentEnv.defaults.description')}</p>
      </div>

      {isLoading && <Spinner />}
      {isError && <p className="text-sm text-red-600 dark:text-red-400">{t('agentEnv.defaults.loadFailed')}</p>}
      {data && rows.length === 0 && (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('agentEnv.defaults.empty')}</p>
      )}

      {rows.length > 0 && (
        <ul className="divide-y divide-gray-200 rounded-lg border border-gray-200 dark:divide-gray-700 dark:border-gray-700">
          {rows.map((row) => (
            <li key={row.name} className="flex flex-wrap items-center gap-3 px-4 py-3">
              <label className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1">
                <input
                  type="checkbox"
                  aria-label={row.name}
                  checked={names.includes(row.name)}
                  disabled={save.isPending || row.missing}
                  onChange={() => toggle(row.name)}
                  className="h-4 w-4 rounded border-gray-300 text-indigo-600 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800"
                />
                <span className="min-w-0 truncate font-mono text-sm text-gray-900 dark:text-gray-100">{row.name}</span>
                {row.secret && <Badge>{t('agentEnv.manager.secretBadge')}</Badge>}
                {row.missing && <Badge color="yellow">{t('agentEnv.defaults.missing')}</Badge>}
                {row.overridden && <Badge color="indigo">{t('agentEnv.defaults.overridden')}</Badge>}
              </label>
              {row.owners.length > 0 && (
                <span className="shrink-0 text-xs text-gray-500 dark:text-gray-400">
                  {row.owners.map(ownerText).join(', ')}
                </span>
              )}
              {row.missing && (
                <Button variant="secondary" size="sm" disabled={save.isPending} onClick={() => toggle(row.name)}>
                  {t('common.remove')}
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}

      {error && (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {error}
        </p>
      )}
      {data && (
        <div className="flex items-center gap-3">
          <Button onClick={submit} disabled={!dirty || save.isPending}>
            {t('common.save')}
          </Button>
          {saved && (
            <>
              <Check className="h-4 w-4 text-green-500 animate-[pulse_0.6s_ease-in-out_2]" aria-hidden="true" />
              <span role="status" className="sr-only">
                {t('common.saved')}
              </span>
            </>
          )}
        </div>
      )}
    </section>
  )
}
