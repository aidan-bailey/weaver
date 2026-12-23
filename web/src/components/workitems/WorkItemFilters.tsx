import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { SlidersHorizontal, ArrowUpDown, Settings, X, Save, Eraser } from 'lucide-react'
import type { ReactNode } from 'react'
import { Input } from '@/components/ui/Input'
import { Tooltip } from '@/components/ui/Tooltip'
import { Modal } from '@/components/ui/Modal'
import { MultiSelect, type MultiSelectOption, type GroupAction } from '@/components/ui/MultiSelect'
import { Select } from '@/components/ui/Select'
import { parseDependency } from '@/utils/dependencies'
import type { WorkItemFilter } from '@/api/workitems'
import type { WorkflowStatus } from '@/api/workflows'
import { COMPLEXITIES, COMPLEXITY_NONE } from '@/utils/complexity'
import type { Milestone } from '@/api/milestones'
import type { SourceRepo } from '@/api/repositories'
import type { ProjectMember } from '@/api/projects'
import type { Label } from '@/api/labelTypes'
import { LabelFilter, LabelFilterSummary } from '@/components/labels/LabelFilter'
import { labelFilterCount, rememberedLabelMode, setLabelLists, showLabelFilterSummary } from '@/utils/labelFilter'
import type { LabelFilterLists } from '@/utils/labelFilter'
import { useAuth } from '@/contexts/AuthContext'
import { useTheme } from '@/contexts/ThemeContext'
import { useDockFrame } from '@/hooks/useDock'
import { statusText } from '@/utils/workflowStatus'
import { useSearchPlaceholder } from '@/hooks/useSearchPlaceholder'
import { sortOptionKeys } from '@/utils/workItemSort'

interface WorkItemFiltersProps {
  filter: WorkItemFilter
  onFilterChange: (filter: WorkItemFilter) => void
  statuses: WorkflowStatus[]
  milestones?: Milestone[]
  repositories?: SourceRepo[]
  /**
   * Every label that reaches the project. A page that passes it (an empty list while it loads, or for
   * a project with none) shows an active label filter's summary; the Labels button shows once there
   * are labels. A page that omits it shows neither.
   */
  labels?: Label[]
  members?: ProjectMember[]
  search: string
  onSearchChange: (value: string) => void
  sort?: string
  order?: 'asc' | 'desc'
  onSort?: (sortKey: string) => void
  onOrderChange?: (order: 'asc' | 'desc') => void
  showDates?: boolean
  onShowDatesChange?: (value: boolean) => void
  onSave?: () => void
  onClearFilters?: () => void
  hasUnsavedChanges?: boolean
  hasActiveSearch?: boolean
  savedSearchSelector?: ReactNode
  savedSearchMobileButton?: ReactNode
  leadingContent?: ReactNode
  leadingContentMobileButton?: ReactNode
  trailingContent?: ReactNode
  trailingContentMobileButton?: ReactNode
  /** Hide the Type filter dropdown (default: false) */
  hideTypeFilter?: boolean
  /** Show the Hierarchy filter dropdown (default: false) */
  showHierarchyFilter?: boolean
  /** Show the Dependencies (blocked / ready) filter (default: false) */
  showDependencyFilter?: boolean
  /** Show the Possible problems filter (default: false) */
  showProblemsFilter?: boolean
  /** Show the Complexity filter dropdown (default: false) */
  showComplexityFilter?: boolean
}

/**
 * The place of a phone dialog opened from a list's filter row: under that row. `--modal-gap` is the same
 * room plus 1rem below, which keeps the dialog's end on the screen (`Modal` caps the panel by it).
 */
export const PHONE_DIALOG_CLASS = '!pt-[10.3rem] [--modal-gap:11.3rem]!'

const NO_LABELS: Label[] = []
const closedCategories = new Set(['done', 'cancelled'])

export function WorkItemFilters({ filter, onFilterChange, statuses, milestones = [], repositories = [], labels, members = [], search, onSearchChange, sort, order, onSort, onOrderChange, showDates, onShowDatesChange, onSave, onClearFilters, hasUnsavedChanges, hasActiveSearch, savedSearchSelector, savedSearchMobileButton, leadingContent, leadingContentMobileButton, trailingContent, trailingContentMobileButton, hideTypeFilter, showHierarchyFilter = false, showDependencyFilter = false, showProblemsFilter = false, showComplexityFilter = false }: WorkItemFiltersProps) {
  const { t } = useTranslation()
  const searchPlaceholder = useSearchPlaceholder(t('workitems.filters.search'))
  const { user } = useAuth()
  const { rendered: dockShown } = useDockFrame()
  const { fontSize } = useTheme()
  // Until every header to sort by shows in the tables: SLA and Updated from xl, Complexity from 2xl, any of them later
  // at the large font size (Updated) and beside the dock, which leaves the tables short of room at any width.
  const sortHidden = dockShown ? '' : showComplexityFilter || fontSize === 'large' ? '2xl:hidden' : 'xl:hidden'
  const [filtersOpen, setFiltersOpen] = useState(false)
  const [sortOpen, setSortOpen] = useState(false)
  const [settingsOpen, setSettingsOpen] = useState(false)
  // Owned here, not by LabelFilter, which the mobile modal mounts only while open: both controls share it.
  const [labelMode, setLabelMode] = useState<'all' | 'any'>('all')
  const nextLabelMode = rememberedLabelMode(filter, labelMode)
  if (nextLabelMode !== labelMode) setLabelMode(nextLabelMode)
  const labelList = labels ?? NO_LABELS
  const hasLabels = labelList.length > 0
  const showLabelSummary = showLabelFilterSummary(labels !== undefined, filter)

  const typeOptions: MultiSelectOption[] = [
    { value: 'task', label: t('workitems.types.task') },
    { value: 'ticket', label: t('workitems.types.ticket') },
    { value: 'bug', label: t('workitems.types.bug') },
    { value: 'feedback', label: t('workitems.types.feedback') },
    { value: 'epic', label: t('workitems.types.epic') },
  ]

  const priorityOptions: MultiSelectOption[] = [
    { value: 'critical', label: t('workitems.priorities.critical') },
    { value: 'high', label: t('workitems.priorities.high') },
    { value: 'medium', label: t('workitems.priorities.medium') },
    { value: 'low', label: t('workitems.priorities.low') },
  ]

  const complexityOptions: MultiSelectOption[] = [
    ...COMPLEXITIES.map((c) => ({ value: c, label: t(`workitems.complexities.${c}`) })),
    { value: COMPLEXITY_NONE, label: t('workitems.filters.complexityNotSet') },
  ]

  const otherMembers = members.filter((m) => m.user_id !== user?.id && m.role !== 'viewer')
  const assigneeOptions: MultiSelectOption[] = [
    { value: 'me', label: t('workitems.filters.assignedToMe') },
    { value: 'unassigned', label: t('workitems.filters.unassigned') },
    ...otherMembers.map((m) => ({ value: m.user_id, label: m.display_name, group: t('workitems.filters.members') })),
  ]

  function buildStatusOptions(ss: WorkflowStatus[]): MultiSelectOption[] {
    const byPos = (a: WorkflowStatus, b: WorkflowStatus) => a.position - b.position
    const open = ss.filter((s) => !closedCategories.has(s.category)).sort(byPos)
    const closed = ss.filter((s) => closedCategories.has(s.category)).sort(byPos)
    return [...open, ...closed].map((s) => ({
      value: s.name,
      label: statusText(t, s.name, s.display_name),
      group: closedCategories.has(s.category) ? t('workitems.filters.statusGroupClosed') : t('workitems.filters.statusGroupOpen'),
    }))
  }

  function setArray(key: 'type' | 'status' | 'priority' | 'complexity' | 'assignee' | 'milestone' | 'repositories' | 'hierarchy', values: string[]) {
    onFilterChange({ ...filter, [key]: values.length > 0 ? values : undefined, cursor: undefined })
  }

  function setLabelFilter(lists: LabelFilterLists) {
    onFilterChange({ ...setLabelLists(filter, lists), cursor: undefined })
  }

  const milestoneOptions: MultiSelectOption[] = [
    { value: 'none', label: t('workitems.filters.noMilestone') },
    ...milestones.filter((m) => m.status === 'open').map((m) => ({
      value: m.id, label: m.name, group: t('workitems.filters.statusGroupOpen'),
    })),
    ...milestones.filter((m) => m.status === 'closed').map((m) => ({
      value: m.id, label: m.name, group: t('milestones.statusClosed'),
    })),
  ]

  const repositoryOptions: MultiSelectOption[] = [
    { value: 'none', label: t('workitems.filters.noRepository') },
    ...repositories.map((r) => ({ value: r.id, label: r.name })),
  ]

  const hierarchyOptions: MultiSelectOption[] = [
    { value: 'top_level', label: t('workitems.filters.topLevelOnly') },
    { value: 'sub_items', label: t('workitems.filters.subItemsOnly') },
    { value: 'has_sub_items', label: t('workitems.filters.hasSubItems') },
  ]

  const statusOptions = buildStatusOptions(statuses)
  const statusGroupActions: GroupAction[] = [
    { label: t('workitems.filters.statusGroupOpen'), values: statuses.filter((s) => !closedCategories.has(s.category)).map((s) => s.name) },
    { label: t('workitems.filters.statusGroupClosed'), values: statuses.filter((s) => closedCategories.has(s.category)).map((s) => s.name) },
  ]

  const activeFilterCount =
    (!hideTypeFilter && filter.type?.length ? 1 : 0) +
    (filter.priority?.length ? 1 : 0) +
    (showComplexityFilter && filter.complexity?.length ? 1 : 0) +
    (filter.status?.length ? 1 : 0) +
    (filter.assignee?.length ? 1 : 0) +
    (filter.milestone?.length ? 1 : 0) +
    (filter.repositories?.length ? 1 : 0) +
    (labelFilterCount(filter) > 0 ? 1 : 0) +
    (showHierarchyFilter && filter.hierarchy?.length ? 1 : 0) +
    (showDependencyFilter && filter.dependency ? 1 : 0) +
    (showProblemsFilter && filter.has_problems ? 1 : 0)

  function dependencySelect(id: string) {
    return (
      <Select
        id={id}
        aria-label={t('workitems.filters.dependency')}
        value={filter.dependency ?? ''}
        onChange={(e) => onFilterChange({ ...filter, dependency: parseDependency(e.target.value), cursor: undefined })}
        className="py-1.5"
      >
        <option value="">{t('workitems.filters.dependencyAll')}</option>
        <option value="blocked">{t('workitems.filters.dependencyBlocked')}</option>
        <option value="ready">{t('workitems.filters.dependencyReady')}</option>
      </Select>
    )
  }

  function problemsSelect(id: string) {
    return (
      <Select
        id={id}
        aria-label={t('workitems.filters.problems')}
        value={filter.has_problems ? 'true' : ''}
        onChange={(e) => onFilterChange({ ...filter, has_problems: e.target.value === 'true' || undefined, cursor: undefined })}
        className="py-1.5"
      >
        <option value="">{t('workitems.filters.problemsAll')}</option>
        <option value="true">{t('workitems.filters.problemsOnly')}</option>
      </Select>
    )
  }

  const sortLabels: Record<string, string> = {
    created_at: t('workitems.sort.created'),
    updated_at: t('workitems.sort.updated'),
    priority: t('workitems.sort.priority'),
    complexity: t('workitems.sort.complexity'),
    title: t('workitems.sort.name'),
    type: t('workitems.sort.type'),
    status: t('workitems.sort.status'),
    item_number: t('workitems.sort.number'),
    sla_target_at: t('workitems.sort.sla'),
  }
  const sortOptions = sortOptionKeys(showComplexityFilter).map((key) => ({ key, label: sortLabels[key] }))

  const isDefaultSort = !sort || (sort === 'created_at' && order === 'desc')
  const sortMark = !isDefaultSort && (
    <span className="absolute -top-0.5 -right-1.5 flex h-4 w-4 items-center justify-center rounded-full bg-indigo-600 text-[10px] font-bold text-white">
      !
    </span>
  )

  return (
    <>
      {/* Desktop: content-sized wrapping layout. Where the Sort button is beside the complexity filter the gaps are closer,
          so that the global list's bar still fits one row at 1280px. */}
      <div className={`hidden lg:flex flex-wrap items-center gap-2 ${onSort && showComplexityFilter ? 'xl:max-2xl:gap-x-1.5' : ''}`} data-testid="desktop-filter-bar">
        {leadingContent && (
          <div className="shrink-0">{leadingContent}</div>
        )}
        {savedSearchSelector && (
          <div className="shrink-0 max-w-[15rem]">{savedSearchSelector}</div>
        )}
        {!hideTypeFilter && (
          <div className="shrink-0">
            <MultiSelect options={typeOptions} selected={filter.type ?? []} onChange={(v) => setArray('type', v)} placeholder={t('workitems.filters.allTypes')} />
          </div>
        )}
        <div className="shrink-0">
          <MultiSelect options={priorityOptions} selected={filter.priority ?? []} onChange={(v) => setArray('priority', v)} placeholder={t('workitems.filters.allPriorities')} />
        </div>
        {showComplexityFilter && (
          <div className="shrink-0">
            <MultiSelect options={complexityOptions} selected={filter.complexity ?? []} onChange={(v) => setArray('complexity', v)} placeholder={t('workitems.filters.allComplexities')} />
          </div>
        )}
        <div className="shrink-0">
          <MultiSelect options={statusOptions} selected={filter.status ?? []} onChange={(v) => setArray('status', v)} placeholder={t('workitems.filters.allStatuses')} groupActions={statusGroupActions} />
        </div>
        <div className="shrink-0">
          <MultiSelect options={assigneeOptions} selected={filter.assignee ?? []} onChange={(v) => setArray('assignee', v)} placeholder={t('workitems.filters.allAssignees')} searchable />
        </div>
        {milestones.length > 0 && (
          <div className="shrink-0">
            <MultiSelect options={milestoneOptions} selected={filter.milestone ?? []} onChange={(v) => setArray('milestone', v)} placeholder={t('workitems.filters.allMilestones')} />
          </div>
        )}
        {repositories.length > 0 && (
          <div className="shrink-0">
            <MultiSelect options={repositoryOptions} selected={filter.repositories ?? []} onChange={(v) => setArray('repositories', v)} placeholder={t('workitems.filters.allRepositories')} />
          </div>
        )}
        {hasLabels && (
          <div className="shrink-0">
            <LabelFilter labels={labelList} value={filter} onChange={setLabelFilter} rememberedMode={labelMode} onRememberedModeChange={setLabelMode} />
          </div>
        )}
        {showHierarchyFilter && (
          <div className="shrink-0">
            <MultiSelect options={hierarchyOptions} selected={filter.hierarchy ?? []} onChange={(v) => setArray('hierarchy', v)} placeholder={t('workitems.filters.allHierarchy')} />
          </div>
        )}
        {showDependencyFilter && (
          <div className="shrink-0">{dependencySelect('dependency-filter')}</div>
        )}
        {showProblemsFilter && (
          <div className="shrink-0">{problemsSelect('problems-filter')}</div>
        )}
        {(onSort || onSave || onClearFilters || trailingContent) && (
          <div className={`ml-auto flex items-center gap-2 shrink-0 ${onSort && showComplexityFilter ? 'xl:max-2xl:gap-x-1' : ''}`}>
            {onSort && (
              <div className={`shrink-0 ${sortHidden}`}>
                <Tooltip content={t('workitems.sort.title')}>
                  <button
                    onClick={() => setSortOpen(true)}
                    className="relative shrink-0 py-2.5 px-2.5 inline-flex items-center justify-center rounded-md border border-gray-300 dark:border-gray-600 text-gray-500 dark:text-gray-400 hover:text-indigo-600 dark:hover:text-indigo-400 hover:bg-gray-100 dark:hover:bg-gray-800"
                    aria-label={t('workitems.sort.title')}
                  >
                    <ArrowUpDown className="h-4 w-4" />
                    {sortMark}
                  </button>
                </Tooltip>
              </div>
            )}
            {onSave && (
              <Tooltip content={t('workitems.filters.save')}>
                <button
                  onClick={onSave}
                  className="relative shrink-0 py-2.5 px-2.5 inline-flex items-center justify-center rounded-md border border-gray-300 dark:border-gray-600 text-gray-500 dark:text-gray-400 hover:text-indigo-600 dark:hover:text-indigo-400 hover:bg-gray-100 dark:hover:bg-gray-800"
                  aria-label={t('workitems.filters.save')}
                >
                  <Save className="h-4 w-4" />
                  {hasActiveSearch && hasUnsavedChanges && (
                    <span className="absolute -top-1 -right-1 flex h-2 w-2 rounded-full bg-amber-500" />
                  )}
                </button>
              </Tooltip>
            )}
            {onClearFilters && (
              <Tooltip content={t('workitems.filters.clearAll')}>
                <button
                  onClick={onClearFilters}
                  className="shrink-0 py-2.5 px-2.5 inline-flex items-center justify-center rounded-md border border-gray-300 dark:border-gray-600 text-gray-500 dark:text-gray-400 hover:text-indigo-600 dark:hover:text-indigo-400 hover:bg-gray-100 dark:hover:bg-gray-800"
                  aria-label={t('workitems.filters.clearAll')}
                >
                  <Eraser className="h-4 w-4" />
                </button>
              </Tooltip>
            )}
            {trailingContent && (
              <div className="shrink-0">{trailingContent}</div>
            )}
          </div>
        )}
      </div>

      {showLabelSummary && (
        <LabelFilterSummary labels={labelList} value={filter} onChange={setLabelFilter} className="hidden lg:flex" />
      )}

      {/* Mobile: search bar + icons on same row; the icons wrap under the search bar when a page adds enough of them to push it below a usable width */}
      <div className="flex flex-wrap lg:hidden items-center gap-2">
        <div className="flex-1 min-w-44 relative">
          <Input
            placeholder={searchPlaceholder}
            value={search}
            onChange={(e) => onSearchChange(e.target.value)}
            className="!py-2.5 pr-8"
          />
          {search && (
            <button
              onClick={() => onSearchChange('')}
              className="absolute right-2 top-1/2 -translate-y-1/2 p-0.5 rounded text-gray-400 hover:text-gray-600 dark:hover:text-gray-300"
              aria-label={t('common.clear')}
            >
              <X className="h-4 w-4" />
            </button>
          )}
        </div>
        {leadingContentMobileButton && (
          <div className="shrink-0">{leadingContentMobileButton}</div>
        )}
        {savedSearchMobileButton && (
          <div className="shrink-0">{savedSearchMobileButton}</div>
        )}
        {onSort && (
          <button
            onClick={() => setSortOpen(true)}
            className="relative shrink-0 p-2.5 rounded-md border border-gray-300 dark:border-gray-600 text-gray-500 dark:text-gray-400 hover:bg-gray-100 dark:hover:bg-gray-800"
            aria-label={t('workitems.sort.title')}
          >
            <ArrowUpDown className="h-5 w-5" />
            {sortMark}
          </button>
        )}
        <button
          onClick={() => setFiltersOpen(true)}
          className="relative shrink-0 p-2.5 rounded-md border border-gray-300 dark:border-gray-600 text-gray-500 dark:text-gray-400 hover:bg-gray-100 dark:hover:bg-gray-800"
          aria-label={t('workitems.filters.title')}
        >
          <SlidersHorizontal className="h-5 w-5" />
          {activeFilterCount > 0 && (
            <span className="absolute -top-0.5 -right-1.5 flex h-4 w-4 items-center justify-center rounded-full bg-indigo-600 text-[10px] font-bold text-white">
              {activeFilterCount}
            </span>
          )}
        </button>
        {onShowDatesChange && (
          <button
            onClick={() => setSettingsOpen(true)}
            className="relative shrink-0 p-2.5 rounded-md border border-gray-300 dark:border-gray-600 text-gray-500 dark:text-gray-400 hover:bg-gray-100 dark:hover:bg-gray-800"
            aria-label={t('workitems.settings.title')}
          >
            <Settings className="h-5 w-5" />
          </button>
        )}
        {trailingContentMobileButton && (
          <div className="shrink-0">{trailingContentMobileButton}</div>
        )}
      </div>

      {/* Sort modal, for the widths without every column's header */}
      {onSort && onOrderChange && (
        <Modal open={sortOpen} onClose={() => setSortOpen(false)} title={t('workitems.sort.title')} position="top" containerClassName={PHONE_DIALOG_CLASS}>
          <div className="space-y-1">
            {sortOptions.map((opt) => {
              const isActive = sort === opt.key
              return (
                <div key={opt.key} className="flex items-center gap-1">
                  <button
                    onClick={() => onSort(opt.key)}
                    className={`flex-1 text-start px-3 py-2.5 rounded-md text-sm ${
                      isActive
                        ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300 font-medium'
                        : 'text-gray-700 dark:text-gray-300 hover:bg-gray-100 dark:hover:bg-gray-700'
                    }`}
                  >
                    {opt.label}
                  </button>
                  {isActive && (
                    <div className="flex shrink-0">
                      <Tooltip content={t('workitems.sort.asc')}>
                        <button
                          onClick={() => onOrderChange('asc')}
                          className={`px-3 py-2.5 rounded-l-md text-base font-medium border ${
                            order === 'asc'
                              ? 'bg-indigo-100 text-indigo-700 border-indigo-300 dark:bg-indigo-900/40 dark:text-indigo-300 dark:border-indigo-700'
                              : 'bg-white text-gray-500 border-gray-300 hover:bg-gray-50 dark:bg-gray-800 dark:text-gray-400 dark:border-gray-600 dark:hover:bg-gray-700'
                          }`}
                        >
                          {'\u2191'}
                        </button>
                      </Tooltip>
                      <Tooltip content={t('workitems.sort.desc')}>
                        <button
                          onClick={() => onOrderChange('desc')}
                          className={`px-3 py-2.5 rounded-r-md text-base font-medium border-t border-r border-b ${
                            order === 'desc'
                              ? 'bg-indigo-100 text-indigo-700 border-indigo-300 dark:bg-indigo-900/40 dark:text-indigo-300 dark:border-indigo-700'
                              : 'bg-white text-gray-500 border-gray-300 hover:bg-gray-50 dark:bg-gray-800 dark:text-gray-400 dark:border-gray-600 dark:hover:bg-gray-700'
                          }`}
                        >
                          {'\u2193'}
                        </button>
                      </Tooltip>
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        </Modal>
      )}

      {/* Mobile settings modal */}
      {onShowDatesChange && (
        <Modal open={settingsOpen} onClose={() => setSettingsOpen(false)} title={t('workitems.settings.title')} position="top" containerClassName={PHONE_DIALOG_CLASS}>
          <label className="flex items-center justify-between cursor-pointer">
            <span className="text-sm font-medium text-gray-700 dark:text-gray-300">{t('workitems.settings.showDates')}</span>
            <button
              type="button"
              role="switch"
              aria-checked={showDates}
              onClick={() => onShowDatesChange(!showDates)}
              className={`relative inline-flex h-6 w-11 shrink-0 rounded-full border-2 border-transparent transition-colors ${
                showDates ? 'bg-indigo-600' : 'bg-gray-200 dark:bg-gray-600'
              }`}
            >
              <span className={`pointer-events-none inline-block h-5 w-5 rounded-full bg-white shadow ring-0 transition-transform ${
                showDates ? 'translate-x-5 rtl:-translate-x-5' : 'translate-x-0'
              }`} />
            </button>
          </label>
        </Modal>
      )}

      {/* Mobile filter modal */}
      <Modal open={filtersOpen} onClose={() => setFiltersOpen(false)} position="top" containerClassName={PHONE_DIALOG_CLASS} title={
        <span className="flex items-center flex-1">
          <span>{t('workitems.filters.title')}</span>
          <span className="flex items-center justify-center gap-2 flex-1">
            {onSave && (
              <button
                // The save dialog takes this one's place: Escape closes every dialog that is open.
                onClick={() => { setFiltersOpen(false); onSave() }}
                className="relative p-2.5 rounded-md border border-gray-300 dark:border-gray-600 text-gray-500 dark:text-gray-400 hover:text-indigo-600 dark:hover:text-indigo-400 hover:bg-gray-100 dark:hover:bg-gray-700"
                aria-label={t('workitems.filters.save')}
              >
                <Save className="h-5 w-5" />
                {hasActiveSearch && hasUnsavedChanges && (
                  <span className="absolute -top-1 -right-1 flex h-2 w-2 rounded-full bg-amber-500" />
                )}
              </button>
            )}
            {onClearFilters && (
              <button
                onClick={onClearFilters}
                className="p-2.5 rounded-md border border-gray-300 dark:border-gray-600 text-gray-500 dark:text-gray-400 hover:text-indigo-600 dark:hover:text-indigo-400 hover:bg-gray-100 dark:hover:bg-gray-700"
                aria-label={t('workitems.filters.clearAll')}
              >
                <Eraser className="h-5 w-5" />
              </button>
            )}
          </span>
        </span>
      }>
        <div className="space-y-4">
          {!hideTypeFilter && (
            <div>
              <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">{t('workitems.filters.allTypes')}</label>
              <MultiSelect options={typeOptions} selected={filter.type ?? []} onChange={(v) => setArray('type', v)} placeholder={t('workitems.filters.allTypes')} />
            </div>
          )}
          <div>
            <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">{t('workitems.filters.allPriorities')}</label>
            <MultiSelect options={priorityOptions} selected={filter.priority ?? []} onChange={(v) => setArray('priority', v)} placeholder={t('workitems.filters.allPriorities')} />
          </div>
          {showComplexityFilter && (
            <div>
              <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">{t('workitems.filters.allComplexities')}</label>
              <MultiSelect options={complexityOptions} selected={filter.complexity ?? []} onChange={(v) => setArray('complexity', v)} placeholder={t('workitems.filters.allComplexities')} />
            </div>
          )}
          <div>
            <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">{t('workitems.filters.allStatuses')}</label>
            <MultiSelect options={statusOptions} selected={filter.status ?? []} onChange={(v) => setArray('status', v)} placeholder={t('workitems.filters.allStatuses')} groupActions={statusGroupActions} />
          </div>
          <div>
            <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">{t('workitems.filters.allAssignees')}</label>
            <MultiSelect options={assigneeOptions} selected={filter.assignee ?? []} onChange={(v) => setArray('assignee', v)} placeholder={t('workitems.filters.allAssignees')} searchable />
          </div>
          {milestones.length > 0 && (
            <div>
              <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">{t('workitems.filters.allMilestones')}</label>
              <MultiSelect options={milestoneOptions} selected={filter.milestone ?? []} onChange={(v) => setArray('milestone', v)} placeholder={t('workitems.filters.allMilestones')} />
            </div>
          )}
          {repositories.length > 0 && (
            <div>
              <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">{t('workitems.filters.allRepositories')}</label>
              <MultiSelect options={repositoryOptions} selected={filter.repositories ?? []} onChange={(v) => setArray('repositories', v)} placeholder={t('workitems.filters.allRepositories')} />
            </div>
          )}
          {(hasLabels || showLabelSummary) && (
            <div>
              {hasLabels && (
                <>
                  <span className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">{t('workitems.filters.labels')}</span>
                  <LabelFilter labels={labelList} value={filter} onChange={setLabelFilter} rememberedMode={labelMode} onRememberedModeChange={setLabelMode} />
                </>
              )}
              {showLabelSummary && <LabelFilterSummary labels={labelList} value={filter} onChange={setLabelFilter} className="mt-2" />}
            </div>
          )}
          {showHierarchyFilter && (
            <div>
              <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">{t('workitems.filters.allHierarchy')}</label>
              <MultiSelect options={hierarchyOptions} selected={filter.hierarchy ?? []} onChange={(v) => setArray('hierarchy', v)} placeholder={t('workitems.filters.allHierarchy')} />
            </div>
          )}
          {showDependencyFilter && (
            <div>
              <label htmlFor="dependency-filter-mobile" className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">{t('workitems.filters.dependency')}</label>
              {dependencySelect('dependency-filter-mobile')}
            </div>
          )}
          {showProblemsFilter && (
            <div>
              <label htmlFor="problems-filter-mobile" className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">{t('workitems.filters.problems')}</label>
              {problemsSelect('problems-filter-mobile')}
            </div>
          )}
        </div>
      </Modal>
    </>
  )
}
