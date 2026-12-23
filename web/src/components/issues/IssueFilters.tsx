import { useTranslation } from 'react-i18next'
import { Select } from '@/components/ui/Select'
import type { IssueFilter, IssueStateFilter, IssueSummary, IssueWork } from '@/api/githubIssues'
import { useIssueFilterOptions } from '@/hooks/useGitHubIssues'
import { ISSUE_WORK_VALUES, issueWorkKey, repoLabel } from '@/utils/githubIssues'

interface IssueFiltersProps {
  projectKey: string
  filter: IssueFilter
  summary: IssueSummary | undefined
  onChange: (patch: Partial<IssueFilter>) => void
  /** False leaves out the Work filter, for a view that already splits the issues by it. */
  showWork?: boolean
}

/** The sorted names, with `selected` added when the options lack it, so a value from the URL stays selectable. */
function withSelected(names: string[], selected: string | undefined): string[] {
  const all = selected && !names.includes(selected) ? [...names, selected] : names
  return [...all].sort((a, b) => a.localeCompare(b))
}

export function IssueFilters({ projectKey, filter, summary, onChange, showWork = true }: IssueFiltersProps) {
  const { t } = useTranslation()
  const repositories = summary?.repositories ?? []
  // Nothing to filter until the project has a repository.
  const { data: options } = useIssueFilterOptions(projectKey, filter.repository, { enabled: repositories.length > 0 })
  const state: IssueStateFilter = filter.state ?? 'open'
  const stateButtons: { value: IssueStateFilter; label: string; count?: number }[] = [
    { value: 'open', label: t('issues.state.open'), count: summary?.counts.open },
    { value: 'closed', label: t('issues.state.closed'), count: summary?.counts.closed },
    { value: 'all', label: t('issues.filter.all') },
  ]
  const labels = withSelected((options?.labels ?? []).map((l) => l.name), filter.label)
  const assignees = withSelected((options?.assignees ?? []).map((a) => a.login), filter.assignee)

  return (
    <div className="flex flex-wrap items-center gap-2">
      <div role="group" aria-label={t('issues.filter.state')} className="inline-flex rounded-md shadow-sm">
        {stateButtons.map(({ value, label, count }) => (
          <button
            key={value}
            type="button"
            aria-pressed={state === value}
            onClick={() => onChange({ state: value === 'open' ? undefined : value })}
            className={`inline-flex items-center gap-1.5 border px-3 py-1.5 text-sm font-medium first:rounded-l-md last:rounded-r-md -ml-px first:ml-0 focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:z-10 ${
              state === value
                ? 'border-indigo-600 bg-indigo-600 text-white z-10'
                : 'border-gray-300 bg-white text-gray-700 hover:bg-gray-50 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-200 dark:hover:bg-gray-700'
            }`}
          >
            {label}
            {count !== undefined && <span className="tabular-nums opacity-80">{count}</span>}
          </button>
        ))}
      </div>
      {repositories.length > 1 && (
        <div className="w-48">
          <Select
            aria-label={t('issues.filter.repository')}
            value={filter.repository ?? ''}
            onChange={(e) => onChange({ repository: e.target.value || undefined })}
          >
            <option value="">{t('issues.filter.anyRepository')}</option>
            {repositories.map((repo) => (
              <option key={repo.id} value={repo.id}>
                {repoLabel(repo, repositories)}
              </option>
            ))}
          </Select>
        </div>
      )}
      <div className="w-40">
        <Select
          aria-label={t('issues.filter.label')}
          value={filter.label ?? ''}
          onChange={(e) => onChange({ label: e.target.value || undefined })}
        >
          <option value="">{t('issues.filter.anyLabel')}</option>
          {labels.map((name) => (
            <option key={name} value={name}>
              {name}
            </option>
          ))}
        </Select>
      </div>
      <div className="w-40">
        <Select
          aria-label={t('issues.filter.assignee')}
          value={filter.assignee ?? ''}
          onChange={(e) => onChange({ assignee: e.target.value || undefined })}
        >
          <option value="">{t('issues.filter.anyAssignee')}</option>
          {assignees.map((login) => (
            <option key={login} value={login}>
              {login}
            </option>
          ))}
        </Select>
      </div>
      {showWork && (
        <div className="w-40">
          <Select
            aria-label={t('issues.filter.work')}
            value={filter.work ?? ''}
            onChange={(e) => onChange({ work: (e.target.value || undefined) as IssueWork | undefined })}
          >
            <option value="">{t('issues.filter.anyWork')}</option>
            {ISSUE_WORK_VALUES.map((work) => (
              <option key={work} value={work}>
                {t(issueWorkKey(work))}
              </option>
            ))}
          </Select>
        </div>
      )}
    </div>
  )
}
