import { useState, useRef, useCallback, useEffect } from 'react'
import { useParams } from 'react-router-dom'
import { useTranslation, Trans } from 'react-i18next'
import {
  useProjectWorkflows,
  useProjectWorkflowDetail,
  useCreateProjectWorkflow,
  useUpdateProjectWorkflow,
  useDeleteProjectWorkflow,
  useAvailableStatuses,
} from '@/hooks/useWorkflows'
import { useMembers, useProject, useUpdateProject, useTypeWorkflows, useUpdateTypeWorkflow } from '@/hooks/useProjects'
import {
  useEscalationLists,
  useDeleteEscalationList,
  useEscalationMappings,
  useUpdateEscalationMapping,
  useDeleteEscalationMapping,
} from '@/hooks/useEscalation'
import { useSLATargets } from '@/hooks/useSLA'
import { useTeams } from '@/hooks/useTeams'
import { useAuth } from '@/contexts/AuthContext'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { TimezoneSelect } from '@/components/ui/TimezoneSelect'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { Badge } from '@/components/ui/Badge'
import { Avatar } from '@/components/ui/Avatar'
import { Tabs } from '@/components/ui/Tabs'
import { Lock, Plus, Pencil, Trash2, ArrowRight, Check, Eye, Clock, ChevronDown, ChevronRight, ChevronLeft, AlertTriangle, Users } from 'lucide-react'
import { Tooltip } from '@/components/ui/Tooltip'
import { SLAConfigModal } from '@/components/SLAConfigModal'
import { EscalationListModal } from '@/components/EscalationListModal'
import { WorkflowStatusesEditor } from '@/components/workflows/WorkflowStatusesEditor'
import { WorkflowAgentSettings, WorkflowAgentSettingsView } from '@/components/workflows/WorkflowAgentSettings'
import { agentSettingsInput, keptMergedStatus } from '@/utils/workflowSettings'
import { firstBlankDisplayName, type StatusDraft, type TransitionDraft } from '@/utils/workflowStatusDraft'
import { getLocalizedError } from '@/utils/apiError'
import { hiddenSides } from '@/utils/sidewaysScroll'
import { statusLabel, statusText } from '@/utils/workflowStatus'

const CATEGORY_COLORS: Record<string, 'blue' | 'indigo' | 'green' | 'gray'> = {
  todo: 'blue',
  in_progress: 'indigo',
  done: 'green',
  cancelled: 'gray',
}

export function ProjectWorkflowsPage() {
  const { t } = useTranslation()
  const { projectKey } = useParams<{ projectKey: string }>()
  const { user } = useAuth()
  const { data: members } = useMembers(projectKey ?? '')
  const { data: workflows, isLoading } = useProjectWorkflows(projectKey ?? '')
  const { data: project } = useProject(projectKey ?? '')
  const updateProjectMutation = useUpdateProject(projectKey ?? '')
  const { data: typeWorkflows } = useTypeWorkflows(projectKey ?? '')
  const updateTypeWorkflowMutation = useUpdateTypeWorkflow(projectKey ?? '')
  const { data: slaTargets } = useSLATargets(projectKey ?? '')
  const { data: projectTeams } = useTeams(projectKey ?? '')

  const [activeTab, setActiveTab] = useState('workflow')

  const [editorOpen, setEditorOpen] = useState(false)
  const [editingWorkflowId, setEditingWorkflowId] = useState<string | null>(null)
  const [viewingWorkflowId, setViewingWorkflowId] = useState<string | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<{ id: string; name: string } | null>(null)
  const [error, setError] = useState('')
  const [savedId, setSavedId] = useState<string | null>(null)
  const [workflowError, setWorkflowError] = useState('')

  // SLA modal state
  const [slaModalType, setSlaModalType] = useState<string | null>(null)
  const [slaModalWorkflowId, setSlaModalWorkflowId] = useState<string | null>(null)

  // Escalation state
  const { data: escalationLists } = useEscalationLists(projectKey ?? '')
  const { data: escalationMappings } = useEscalationMappings(projectKey ?? '')
  const deleteEscalationMutation = useDeleteEscalationList(projectKey ?? '')
  const updateEscalationMappingMutation = useUpdateEscalationMapping(projectKey ?? '')
  const deleteEscalationMappingMutation = useDeleteEscalationMapping(projectKey ?? '')
  const [escalationEditorOpen, setEscalationEditorOpen] = useState(false)
  const [editingEscalationId, setEditingEscalationId] = useState<string | null>(null)
  const [escalationDeleteTarget, setEscalationDeleteTarget] = useState<{ id: string; name: string } | null>(null)
  const [escalationSavedId, setEscalationSavedId] = useState<string | null>(null)
  const [escalationError, setEscalationError] = useState('')
  const [escalationMappingError, setEscalationMappingError] = useState('')
  const [expandedEscalationIds, setExpandedEscalationIds] = useState<Set<string>>(new Set())

  // Business hours state
  const [bhDays, setBhDays] = useState<number[] | null>(null)
  const [bhStart, setBhStart] = useState<number | null>(null)
  const [bhEnd, setBhEnd] = useState<number | null>(null)
  const [bhTimezone, setBhTimezone] = useState<string | null>(null)
  const [bhError, setBhError] = useState('')

  // Inline checkmark indicators
  const [saved, setSaved] = useState<Record<string, boolean>>({})
  function showSaved(key: string) {
    setSaved((prev) => ({ ...prev, [key]: true }))
    setTimeout(() => setSaved((prev) => ({ ...prev, [key]: false })), 2000)
  }

  const deleteMutation = useDeleteProjectWorkflow(projectKey ?? '')

  // Determine permissions
  const currentUserMember = members?.find((m) => m.user_id === user?.id)
  const currentUserRole = currentUserMember?.role ?? (user?.global_role === 'admin' ? 'owner' : null)
  const canManage = currentUserRole === 'owner' || currentUserRole === 'admin' || user?.global_role === 'admin'

  if (isLoading) {
    return (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    )
  }

  const systemWorkflows = workflows?.filter((w) => w.is_default || !w.project_id) ?? []
  const projectWorkflows = workflows?.filter((w) => !w.is_default && w.project_id) ?? []

  function flashSaved(id: string) {
    setSavedId(id)
    setTimeout(() => setSavedId(null), 2000)
  }

  function handleDelete() {
    if (!deleteTarget) return
    setError('')
    deleteMutation.mutate(deleteTarget.id, {
      onSuccess: () => {
        setDeleteTarget(null)
      },
      onError: (err) => {
        setError(getLocalizedError(err, t, 'workflows.deleteError'))
        setDeleteTarget(null)
      },
    })
  }

  function openEditor(workflowId?: string) {
    setEditingWorkflowId(workflowId ?? null)
    setEditorOpen(true)
  }

  const tabs = [
    { key: 'workflow', label: t('workflows.tab.workflow') },
    { key: 'escalation', label: t('workflows.tab.escalation') },
  ]

  return (
    <div className="max-w-3xl mx-auto space-y-6">
      {/* Page Header */}
      <div className="sticky-page-header [--page-header-gap:1.5rem]">
        <h2 className="text-xl font-semibold text-gray-900 dark:text-gray-100">{t('workflows.title')}</h2>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('workflows.description')}</p>
      </div>

      <Tabs tabs={tabs} activeTab={activeTab} onTabChange={setActiveTab} />

      {activeTab === 'workflow' && (<>
      {/* Workflow Definitions */}
      <div>
        <div className="flex items-center justify-between gap-3">
          <div>
            <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100">{t('workflows.definitionsTitle')}</h2>
            <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('workflows.definitionsDescription')}</p>
          </div>
          {canManage && (
            <Button onClick={() => openEditor()} className="shrink-0 border border-transparent">
              <span className="sm:hidden">{t('workitems.newShort')}</span>
              <span className="hidden sm:inline">{t('workflows.create')}</span>
            </Button>
          )}
        </div>
      </div>

      {error && <p className="text-sm text-red-600 dark:text-red-400">{error}</p>}

      {/* System Workflows */}
      {systemWorkflows.length > 0 && (
        <div>
          <h3 className="text-sm font-medium text-gray-500 dark:text-gray-400 mb-2 flex items-center gap-1.5">
            <Lock className="h-3.5 w-3.5" />
            {t('workflows.systemWorkflows')}
          </h3>
          <div className="border border-gray-200 dark:border-gray-700 rounded-lg divide-y divide-gray-200 dark:divide-gray-700">
            {systemWorkflows.map((wf) => (
              <div key={wf.id} className="p-4">
                <div className="flex items-center justify-between mb-2">
                  <div className="flex items-center gap-2">
                    <span className="text-sm font-medium text-gray-900 dark:text-gray-100">{wf.name}</span>
                    <Badge color="gray">{t('common.system')}</Badge>
                  </div>
                  <Tooltip content={t('workflows.viewDetails')}>
                    <Button variant="ghost" size="sm" aria-label={t('workflows.viewDetails')} onClick={() => setViewingWorkflowId(wf.id)}>
                      <Eye className="h-3.5 w-3.5" />
                    </Button>
                  </Tooltip>
                </div>
                {wf.description && (
                  <p className="text-xs text-gray-500 dark:text-gray-400 mb-2">{wf.description}</p>
                )}
                <div className="flex flex-wrap gap-1.5">
                  {wf.statuses.map((s) => (
                    <Badge key={s.name} color={CATEGORY_COLORS[s.category] ?? 'gray'}>
                      {statusText(t, s.name, s.display_name)}
                    </Badge>
                  ))}
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Project Workflows */}
      <div>
        <h3 className="text-sm font-medium text-gray-500 dark:text-gray-400 mb-2">
          {t('workflows.projectWorkflows')}
        </h3>
        {projectWorkflows.length === 0 ? (
          <div className="border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-6 text-center">
            <p className="text-sm text-gray-500 dark:text-gray-400">{t('workflows.noProjectWorkflows')}</p>
            {canManage && (
              <Button size="sm" variant="secondary" className="mt-3" onClick={() => openEditor()}>
                <Plus className="h-4 w-4 mr-1" />
                {t('workflows.createFirst')}
              </Button>
            )}
          </div>
        ) : (
          <div className="border border-gray-200 dark:border-gray-700 rounded-lg divide-y divide-gray-200 dark:divide-gray-700">
            {projectWorkflows.map((wf) => (
              <div key={wf.id} className="p-4">
                <div className="flex items-center justify-between mb-2">
                  <div>
                    <span className="text-sm font-medium text-gray-900 dark:text-gray-100">{wf.name}</span>
                    {wf.description && (
                      <p className="text-xs text-gray-500 dark:text-gray-400 mt-0.5">{wf.description}</p>
                    )}
                  </div>
                  <div className="flex items-center gap-1">
                    {savedId === wf.id && <Check className="h-5 w-5 text-green-500 animate-[pulse_0.6s_ease-in-out_2]" />}
                    <Tooltip content={t('workflows.viewDetails')}>
                      <Button variant="ghost" size="sm" aria-label={t('workflows.viewDetails')} onClick={() => setViewingWorkflowId(wf.id)}>
                        <Eye className="h-3.5 w-3.5" />
                      </Button>
                    </Tooltip>
                    {canManage && (
                      <>
                        <Tooltip content={t('common.edit')}>
                          <Button
                            variant="ghost"
                            size="sm"
                            aria-label={t('admin.workflows.editFor', { name: wf.name })}
                            onClick={() => openEditor(wf.id)}
                          >
                            <Pencil className="h-3.5 w-3.5" />
                          </Button>
                        </Tooltip>
                        <Tooltip content={t('common.delete')}>
                          <Button variant="ghost" size="sm" aria-label={t('common.delete')} onClick={() => setDeleteTarget({ id: wf.id, name: wf.name })}>
                            <Trash2 className="h-3.5 w-3.5 text-red-500" />
                          </Button>
                        </Tooltip>
                      </>
                    )}
                  </div>
                </div>
                <div className="flex flex-wrap gap-1.5">
                  {wf.statuses.map((s) => (
                    <Badge key={s.name} color={CATEGORY_COLORS[s.category] ?? 'gray'}>
                      {statusText(t, s.name, s.display_name)}
                    </Badge>
                  ))}
                </div>
              </div>
            ))}
          </div>
        )}
      </div>

      {/* Mapping */}
      <div>
        <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100">{t('workflows.mappingTitle')}</h2>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('workflows.mappingDescription')}</p>
      </div>

      {workflowError && <p className="text-sm text-red-600 dark:text-red-400">{workflowError}</p>}

      <div className="border border-gray-200 dark:border-gray-700 rounded-lg divide-y divide-gray-200 dark:divide-gray-700">
        {['task', 'ticket', 'bug', 'feedback', 'epic'].map((itemType) => {
          const mapping = typeWorkflows?.find((tw) => tw.work_item_type === itemType)
          return (
            <div key={itemType} className="flex items-center justify-between gap-3 p-3">
              <span className="shrink-0 text-sm font-medium text-gray-900 dark:text-gray-100">
                {t(`workitems.types.${itemType}`)}
              </span>
              <div className="flex min-w-0 items-center gap-2">
                {saved[`wf:${itemType}`] && (
                  <Check className="h-5 w-5 shrink-0 text-green-500 animate-[pulse_0.6s_ease-in-out_2]" />
                )}
                <select
                  aria-label={t(`workitems.types.${itemType}`)}
                  className="min-w-0 truncate rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-3 py-1.5 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 disabled:opacity-60 disabled:cursor-not-allowed"
                  value={mapping?.workflow_id ?? ''}
                  onChange={(e) => {
                    setWorkflowError('')
                    updateTypeWorkflowMutation.mutate(
                      { workItemType: itemType, workflowId: e.target.value },
                      {
                        onSuccess: () => {
                          showSaved(`wf:${itemType}`)
                        },
                        onError: (err) => {
                          setWorkflowError(getLocalizedError(err, t, 'projects.settings.workflowUpdateError'))
                        },
                      },
                    )
                  }}
                  disabled={!canManage || updateTypeWorkflowMutation.isPending}
                >
                  {!mapping && <option value="">{t('projects.settings.selectWorkflow')}</option>}
                  {workflows?.map((wf) => (
                    <option key={wf.id} value={wf.id}>{wf.name}</option>
                  ))}
                </select>
              </div>
            </div>
          )
        })}
      </div>
      </>)}

      {activeTab === 'escalation' && (<>
      {/* Escalation Lists */}
      <div>
        <div className="flex items-center justify-between gap-3">
          <div>
            <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100">{t('escalation.title')}</h2>
            <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('escalation.description')}</p>
          </div>
          {canManage && (
            <Button onClick={() => { setEditingEscalationId(null); setEscalationEditorOpen(true) }} className="shrink-0 border border-transparent">
              <span className="sm:hidden">{t('workitems.newShort')}</span>
              <span className="hidden sm:inline">{t('escalation.create')}</span>
            </Button>
          )}
        </div>
      </div>

      {escalationError && <p className="text-sm text-red-600 dark:text-red-400">{escalationError}</p>}

      {(!escalationLists || escalationLists.length === 0) ? (
        <div className="border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-6 text-center">
          <p className="text-sm text-gray-500 dark:text-gray-400">{t('escalation.noLists')}</p>
        </div>
      ) : (
        <div className="border border-gray-200 dark:border-gray-700 rounded-lg divide-y divide-gray-200 dark:divide-gray-700">
          {escalationLists.map((el) => {
            const isExpanded = expandedEscalationIds.has(el.id)
            return (
              <div key={el.id} className="p-4">
                {/* Row 1: chevron + name (truncated) + actions */}
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    className="flex items-center gap-2 text-start flex-1 min-w-0"
                    onClick={() => {
                      setExpandedEscalationIds((prev) => {
                        const next = new Set(prev)
                        if (next.has(el.id)) next.delete(el.id)
                        else next.add(el.id)
                        return next
                      })
                    }}
                  >
                    {isExpanded ? <ChevronDown className="h-4 w-4 text-gray-400 shrink-0" /> : <ChevronRight className="h-4 w-4 text-gray-400 shrink-0" />}
                    <span className="text-sm font-medium text-gray-900 dark:text-gray-100 truncate">{el.name}</span>
                  </button>
                  <div className="flex items-center gap-1 shrink-0">
                    {escalationSavedId === el.id && <Check className="h-5 w-5 text-green-500 animate-[pulse_0.6s_ease-in-out_2]" />}
                    {canManage && (
                      <>
                        <Tooltip content={t('common.edit')}>
                          <Button variant="ghost" size="sm" aria-label={t('common.edit')} onClick={() => { setEditingEscalationId(el.id); setEscalationEditorOpen(true) }}>
                            <Pencil className="h-3.5 w-3.5" />
                          </Button>
                        </Tooltip>
                        <Tooltip content={t('common.delete')}>
                          <Button variant="ghost" size="sm" aria-label={t('common.delete')} onClick={() => setEscalationDeleteTarget({ id: el.id, name: el.name })}>
                            <Trash2 className="h-3.5 w-3.5 text-red-500" />
                          </Button>
                        </Tooltip>
                      </>
                    )}
                  </div>
                </div>
                {/* Row 2: level count badge + unmapped warning */}
                <div className="mt-1 ml-6 flex items-center gap-2">
                  <Badge color="gray">
                    {t('escalation.levelCount', { count: el.levels.length })}
                  </Badge>
                  {escalationMappings && !escalationMappings.some((m) => m.escalation_list_id === el.id) && (
                    <span className="inline-flex items-center gap-1 text-xs text-amber-600 dark:text-amber-400">
                      <AlertTriangle className="h-3.5 w-3.5" />
                      {t('escalation.unmappedWarning')}
                    </span>
                  )}
                </div>

                {isExpanded && (
                  <div className="mt-3 ml-6 space-y-2">
                    {el.levels
                      .slice()
                      .sort((a, b) => a.threshold_pct - b.threshold_pct)
                      .map((lv) => (
                        <div key={lv.id} className="flex items-center gap-3">
                          <ThresholdBadge pct={lv.threshold_pct} />
                          {lv.users.length === 0 && (lv.teams ?? []).length === 0 ? (
                            <span className="text-xs text-gray-400">{t('escalation.noRecipients')}</span>
                          ) : (
                            <ScrollableRecipientList users={lv.users} teams={lv.teams ?? []} />
                          )}
                        </div>
                      ))}
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}

      {/* Escalation Mapping */}
      <div>
        <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100">{t('escalation.mappingTitle')}</h2>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('escalation.mappingDescription')}</p>
      </div>

      {escalationMappingError && <p className="text-sm text-red-600 dark:text-red-400">{escalationMappingError}</p>}

      <div className="border border-gray-200 dark:border-gray-700 rounded-lg divide-y divide-gray-200 dark:divide-gray-700">
        {['task', 'ticket', 'bug', 'feedback', 'epic'].map((itemType) => {
          const escMapping = escalationMappings?.find((m) => m.work_item_type === itemType)
          const wfMapping = typeWorkflows?.find((tw) => tw.work_item_type === itemType)
          const hasEscalation = !!escMapping?.escalation_list_id
          const hasSlaForType = slaTargets?.some((t) => t.work_item_type === itemType)
          return (
            <div key={itemType} className="p-3">
              <div className="flex items-center justify-between gap-3">
                <span className="shrink-0 text-sm font-medium text-gray-900 dark:text-gray-100">
                  {t(`workitems.types.${itemType}`)}
                </span>
                <div className="flex min-w-0 flex-1 items-center justify-end gap-2">
                  {/* Takes only the room the select leaves; on a narrower window it gets a line of its own below. */}
                  {hasEscalation && !hasSlaForType && (
                    <span className="hidden flex-1 items-center justify-end gap-1 text-xs text-amber-600 dark:text-amber-400 xl:flex">
                      <AlertTriangle className="h-3.5 w-3.5 shrink-0" />
                      {t('escalation.noSlaWarning')}
                    </span>
                  )}
                  {saved[`esc:${itemType}`] && (
                    <Check className="h-5 w-5 shrink-0 text-green-500 animate-[pulse_0.6s_ease-in-out_2]" />
                  )}
                  <select
                    aria-label={t(`workitems.types.${itemType}`)}
                    className="min-w-0 truncate rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-3 py-1.5 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 disabled:opacity-60 disabled:cursor-not-allowed"
                    value={escMapping?.escalation_list_id ?? ''}
                    onChange={(e) => {
                      setEscalationMappingError('')
                      const val = e.target.value
                      if (!val) {
                        deleteEscalationMappingMutation.mutate(itemType, {
                          onSuccess: () => showSaved(`esc:${itemType}`),
                          onError: (err) => {
                            setEscalationMappingError(getLocalizedError(err, t, 'escalation.saveError'))
                          },
                        })
                      } else {
                        updateEscalationMappingMutation.mutate(
                          { workItemType: itemType, escalationListId: val },
                          {
                            onSuccess: () => showSaved(`esc:${itemType}`),
                            onError: (err) => {
                              setEscalationMappingError(getLocalizedError(err, t, 'escalation.saveError'))
                            },
                          }
                        )
                      }
                    }}
                    disabled={!canManage || updateEscalationMappingMutation.isPending || deleteEscalationMappingMutation.isPending}
                  >
                    <option value="">{t('escalation.none')}</option>
                    {escalationLists?.map((el) => (
                      <option key={el.id} value={el.id}>{el.name}</option>
                    ))}
                  </select>
                  <Tooltip content={canManage ? t('sla.configure') : t('sla.view')}>
                    <button
                      aria-label={canManage ? t('sla.configure') : t('sla.view')}
                      className="rounded-md border border-gray-300 dark:border-gray-600 p-2 text-gray-400 hover:text-indigo-600 dark:hover:text-indigo-400 disabled:opacity-50 disabled:cursor-not-allowed"
                      onClick={() => {
                        if (wfMapping?.workflow_id) {
                          setSlaModalType(itemType)
                          setSlaModalWorkflowId(wfMapping.workflow_id)
                        }
                      }}
                      disabled={!wfMapping?.workflow_id}
                    >
                      <Clock className="h-4 w-4" />
                    </button>
                  </Tooltip>
                </div>
              </div>
              {hasEscalation && !hasSlaForType && (
                <div className="mt-1.5 xl:hidden">
                  <span className="inline-flex items-center gap-1 text-xs text-amber-600 dark:text-amber-400">
                    <AlertTriangle className="h-3.5 w-3.5 shrink-0" />
                    {t('escalation.noSlaWarning')}
                  </span>
                </div>
              )}
            </div>
          )
        })}
      </div>

      {/* Business Hours */}
      {project && (
        <>
          <div>
            <h2 className="text-lg font-semibold text-gray-900 dark:text-gray-100">{t('workflows.businessHoursTitle')}</h2>
            <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('workflows.businessHoursDescription')}</p>
          </div>

          {bhError && <p className="text-sm text-red-600 dark:text-red-400">{bhError}</p>}

          <div className="border border-gray-200 dark:border-gray-700 rounded-lg p-4 space-y-4">
            {(() => {
              const currentDays = bhDays ?? project.business_hours?.days ?? []
              const currentStart = bhStart ?? project.business_hours?.start_hour ?? 9
              const currentEnd = bhEnd ?? project.business_hours?.end_hour ?? 17
              const currentTz = bhTimezone ?? project.business_hours?.timezone ?? Intl.DateTimeFormat().resolvedOptions().timeZone

              const dayLabels = [
                { value: 0, label: t('businessHours.sunday') },
                { value: 1, label: t('businessHours.monday') },
                { value: 2, label: t('businessHours.tuesday') },
                { value: 3, label: t('businessHours.wednesday') },
                { value: 4, label: t('businessHours.thursday') },
                { value: 5, label: t('businessHours.friday') },
                { value: 6, label: t('businessHours.saturday') },
              ]

              const hours = Array.from({ length: 24 }, (_, i) => i)

              return (
                <>
                  <div>
                    <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-2">
                      {t('businessHours.days')}
                    </label>
                    <div className="flex gap-2 flex-wrap">
                      {dayLabels.map((d) => (
                        <button
                          key={d.value}
                          type="button"
                          disabled={!canManage}
                          className={`px-3 py-1.5 text-sm rounded-md border transition-colors disabled:opacity-60 disabled:cursor-not-allowed ${
                            currentDays.includes(d.value)
                              ? 'bg-indigo-100 dark:bg-indigo-900 border-indigo-300 dark:border-indigo-600 text-indigo-700 dark:text-indigo-200'
                              : 'bg-white dark:bg-gray-800 border-gray-300 dark:border-gray-600 text-gray-700 dark:text-gray-300 hover:bg-gray-50 dark:hover:bg-gray-700'
                          }`}
                          onClick={() => {
                            const newDays = currentDays.includes(d.value)
                              ? currentDays.filter((v: number) => v !== d.value)
                              : [...currentDays, d.value].sort()
                            setBhDays(newDays)
                          }}
                        >
                          {d.label}
                        </button>
                      ))}
                    </div>
                  </div>

                  <div className="grid grid-cols-2 gap-4 sm:grid-cols-3">
                    <div>
                      <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">
                        {t('businessHours.startHour')}
                      </label>
                      <select
                        aria-label={t('businessHours.startHour')}
                        className="w-full rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-3 py-1.5 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 disabled:opacity-60 disabled:cursor-not-allowed"
                        value={currentStart}
                        onChange={(e) => setBhStart(Number(e.target.value))}
                        disabled={!canManage}
                      >
                        {hours.map((h) => (
                          <option key={h} value={h}>{String(h).padStart(2, '0')}:00</option>
                        ))}
                      </select>
                    </div>
                    <div>
                      <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">
                        {t('businessHours.endHour')}
                      </label>
                      <select
                        aria-label={t('businessHours.endHour')}
                        className="w-full rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-3 py-1.5 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 disabled:opacity-60 disabled:cursor-not-allowed"
                        value={currentEnd}
                        onChange={(e) => setBhEnd(Number(e.target.value))}
                        disabled={!canManage}
                      >
                        {hours.map((h) => (
                          <option key={h} value={h}>{String(h).padStart(2, '0')}:00</option>
                        ))}
                      </select>
                    </div>
                    <div className="col-span-2 sm:col-span-1">
                      <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">
                        {t('businessHours.timezone')}
                      </label>
                      <TimezoneSelect
                        value={currentTz}
                        onChange={(tz) => setBhTimezone(tz)}
                        disabled={!canManage}
                      />
                    </div>
                  </div>

                  {canManage && (
                    <div className="flex items-center gap-2">
                      <Button
                        disabled={bhDays === null && bhStart === null && bhEnd === null && bhTimezone === null}
                        onClick={() => {
                          setBhError('')
                          updateProjectMutation.mutate(
                            {
                              business_hours: {
                                days: currentDays,
                                start_hour: currentStart,
                                end_hour: currentEnd,
                                timezone: currentTz,
                              },
                            },
                            {
                              onSuccess: () => {
                                setBhDays(null)
                                setBhStart(null)
                                setBhEnd(null)
                                setBhTimezone(null)
                                showSaved('businessHours')
                              },
                              onError: (err) => {
                                setBhError(getLocalizedError(err, t, 'projects.settings.updateError'))
                              },
                            }
                          )
                        }}
                      >
                        {t('common.save')}
                      </Button>
                      {project.business_hours && (
                        <Button
                          variant="secondary"
                          onClick={() => {
                            setBhError('')
                            updateProjectMutation.mutate(
                              { business_hours: null },
                              {
                                onSuccess: () => {
                                  setBhDays(null)
                                  setBhStart(null)
                                  setBhEnd(null)
                                  setBhTimezone(null)
                                  showSaved('businessHours')
                                },
                                onError: (err) => {
                                  setBhError(getLocalizedError(err, t, 'projects.settings.updateError'))
                                },
                              }
                            )
                          }}
                        >
                          {t('businessHours.clear')}
                        </Button>
                      )}
                      {saved.businessHours && (
                        <Check className="h-5 w-5 text-green-500 animate-[pulse_0.6s_ease-in-out_2]" />
                      )}
                    </div>
                  )}
                </>
              )
            })()}
          </div>
        </>
      )}
      </>)}

      {/* Escalation List Modal */}
      {escalationEditorOpen && (
        <EscalationListModal
          open
          onClose={() => { setEscalationEditorOpen(false); setEditingEscalationId(null) }}
          onSave={() => {
            if (editingEscalationId) {
              setEscalationSavedId(editingEscalationId)
              setTimeout(() => setEscalationSavedId(null), 2000)
            }
          }}
          projectKey={projectKey ?? ''}
          editingId={editingEscalationId}
          members={members ?? []}
          teams={projectTeams ?? []}
        />
      )}

      {/* Escalation Delete confirmation modal */}
      <Modal open={!!escalationDeleteTarget} onClose={() => setEscalationDeleteTarget(null)} title={t('escalation.deleteConfirmTitle')}>
        <p className="text-sm text-gray-600 dark:text-gray-300 mb-2">
          <Trans i18nKey="escalation.deleteConfirmBody" values={{ name: escalationDeleteTarget?.name }} components={{ bold: <strong /> }} />
        </p>
        {escalationDeleteTarget && escalationMappings?.some((m) => m.escalation_list_id === escalationDeleteTarget.id) && (
          <p className="text-sm text-amber-600 dark:text-amber-400 mb-4">
            {t('escalation.deleteWarningAssigned')}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={() => setEscalationDeleteTarget(null)}>
            {t('common.cancel')}
          </Button>
          <Button
            variant="danger"
            disabled={deleteEscalationMutation.isPending}
            onClick={() => {
              if (!escalationDeleteTarget) return
              setEscalationError('')
              deleteEscalationMutation.mutate(escalationDeleteTarget.id, {
                onSuccess: () => {
                  setEscalationDeleteTarget(null)
                },
                onError: (err) => {
                  setEscalationError(getLocalizedError(err, t, 'escalation.deleteError'))
                  setEscalationDeleteTarget(null)
                },
              })
            }}
          >
            {deleteEscalationMutation.isPending ? t('common.deleting') : t('common.delete')}
          </Button>
        </div>
      </Modal>

      {/* SLA config modal */}
      {slaModalType && slaModalWorkflowId && (() => {
        const wf = workflows?.find((w) => w.id === slaModalWorkflowId)
        if (!wf) return null
        return (
          <SLAConfigModal
            open
            onClose={() => { setSlaModalType(null); setSlaModalWorkflowId(null) }}
            onSave={() => { showSaved(`esc:${slaModalType}`) }}
            projectKey={projectKey!}
            workItemType={slaModalType}
            workflow={wf}
            hasBusinessHours={!!project?.business_hours}
            readOnly={!canManage}
          />
        )
      })()}

      {/* Workflow Editor Modal */}
      {editorOpen && (
        <WorkflowEditorModal
          projectKey={projectKey ?? ''}
          workflowId={editingWorkflowId}
          onClose={() => {
            setEditorOpen(false)
            setEditingWorkflowId(null)
          }}
          onSuccess={(id) => {
            flashSaved(id)
          }}
        />
      )}

      {/* View Workflow Detail Modal */}
      {viewingWorkflowId && (
        <WorkflowDetailModal
          projectKey={projectKey ?? ''}
          workflowId={viewingWorkflowId}
          onClose={() => setViewingWorkflowId(null)}
        />
      )}

      {/* Delete confirmation modal */}
      <Modal open={!!deleteTarget} onClose={() => setDeleteTarget(null)} title={t('workflows.deleteConfirmTitle')}>
        <p className="text-sm text-gray-600 dark:text-gray-300 mb-4">
          {t('workflows.deleteConfirmBody', { name: deleteTarget?.name })}
        </p>
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={() => setDeleteTarget(null)}>
            {t('common.cancel')}
          </Button>
          <Button variant="danger" disabled={deleteMutation.isPending} onClick={handleDelete}>
            {deleteMutation.isPending ? t('common.deleting') : t('common.delete')}
          </Button>
        </div>
      </Modal>
    </div>
  )
}

// --- Threshold Badge ---

function ThresholdBadge({ pct }: { pct: number }) {
  const color = pct <= 75 ? 'green' : pct <= 100 ? 'yellow' : 'red'
  return <Badge color={color}>{pct}%</Badge>
}

function ScrollableRecipientList({
  users,
  teams,
}: {
  users: { id: string; display_name: string; avatar_url?: string }[]
  teams: { id: string; name: string }[]
}) {
  const { t } = useTranslation()
  const scrollRef = useRef<HTMLDivElement>(null)
  const [canScrollLeft, setCanScrollLeft] = useState(false)
  const [canScrollRight, setCanScrollRight] = useState(false)

  const checkScroll = useCallback(() => {
    const el = scrollRef.current
    if (!el) return
    const { left, right } = hiddenSides(el)
    setCanScrollLeft(left)
    setCanScrollRight(right)
  }, [])

  useEffect(() => {
    checkScroll()
    const el = scrollRef.current
    if (!el) return
    const ro = new ResizeObserver(checkScroll)
    ro.observe(el)
    return () => ro.disconnect()
  }, [checkScroll, users, teams])

  function scroll(direction: 'left' | 'right') {
    scrollRef.current?.scrollBy({ left: direction === 'left' ? -120 : 120, behavior: 'smooth' })
  }

  return (
    <div className="flex items-center gap-1 min-w-0 flex-1">
      {canScrollLeft && (
        <button type="button" aria-label={t('common.scrollLeft')} onClick={() => scroll('left')} className="rtl:order-last shrink-0 p-0.5 text-gray-400 hover:text-gray-600 dark:hover:text-gray-300">
          <ChevronLeft className="h-3.5 w-3.5" />
        </button>
      )}
      <div
        ref={scrollRef}
        onScroll={checkScroll}
        className="flex items-center gap-1.5 overflow-x-auto scrollbar-none min-w-0"
      >
        {teams.map((team) => (
          <span
            key={`team-${team.id}`}
            className="inline-flex items-center gap-1 shrink-0 rounded-full bg-green-50 dark:bg-green-900/30 border border-green-200 dark:border-green-700 px-2 py-0.5 text-xs font-medium text-green-700 dark:text-green-300"
          >
            <Users className="h-3 w-3" />
            {team.name}
          </span>
        ))}
        {users.map((u) => (
          <span
            key={`user-${u.id}`}
            className="inline-flex items-center gap-1 shrink-0 rounded-full bg-indigo-50 dark:bg-indigo-900/30 border border-indigo-200 dark:border-indigo-700 px-2 py-0.5 text-xs font-medium text-indigo-700 dark:text-indigo-300"
          >
            <Avatar name={u.display_name} avatarUrl={u.avatar_url} size="xs" />
            {u.display_name}
          </span>
        ))}
      </div>
      {canScrollRight && (
        <button type="button" aria-label={t('common.scrollRight')} onClick={() => scroll('right')} className="rtl:order-first shrink-0 p-0.5 text-gray-400 hover:text-gray-600 dark:hover:text-gray-300">
          <ChevronRight className="h-3.5 w-3.5" />
        </button>
      )}
    </div>
  )
}

// --- Workflow Detail Modal ---

function WorkflowDetailModal({
  projectKey,
  workflowId,
  onClose,
}: {
  projectKey: string
  workflowId: string
  onClose: () => void
}) {
  const { t } = useTranslation()
  const { data: workflow, isLoading } = useProjectWorkflowDetail(projectKey, workflowId)

  return (
    <Modal open onClose={onClose} title={workflow?.name ?? t('workflows.title')}>
      {isLoading || !workflow ? (
        <div className="flex justify-center py-8"><Spinner /></div>
      ) : (
        <div className="space-y-4">
          {workflow.description && (
            <p className="text-sm text-gray-600 dark:text-gray-300">{workflow.description}</p>
          )}

          <WorkflowAgentSettingsView
            agentMovesItems={workflow.agent_moves_items}
            mergedStatus={workflow.merged_status}
            statuses={workflow.statuses}
          />

          <div>
            <h4 className="text-sm font-medium text-gray-900 dark:text-gray-100 mb-2">{t('workflows.statuses')}</h4>
            <div className="flex flex-wrap gap-1.5">
              {workflow.statuses.map((s) => (
                <Badge key={s.name} color={CATEGORY_COLORS[s.category] ?? 'gray'}>
                  {statusText(t, s.name, s.display_name)}
                </Badge>
              ))}
            </div>
          </div>

          <div>
            <h4 className="text-sm font-medium text-gray-900 dark:text-gray-100 mb-2">{t('workflows.transitions')}</h4>
            {workflow.transitions.length === 0 ? (
              <p className="text-sm text-gray-500 dark:text-gray-400">{t('workflows.noTransitions')}</p>
            ) : (
              <div className="space-y-1">
                {workflow.transitions.map((tr) => {
                  const fromStatus = workflow.statuses.find((s) => s.name === tr.from_status)
                  const toStatus = workflow.statuses.find((s) => s.name === tr.to_status)
                  return (
                    <div key={tr.id} className="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
                      <Badge color={CATEGORY_COLORS[fromStatus?.category ?? ''] ?? 'gray'}>
                        {statusText(t, tr.from_status, fromStatus?.display_name)}
                      </Badge>
                      <ArrowRight className="h-3.5 w-3.5 text-gray-400 shrink-0" />
                      <Badge color={CATEGORY_COLORS[toStatus?.category ?? ''] ?? 'gray'}>
                        {statusText(t, tr.to_status, toStatus?.display_name)}
                      </Badge>
                      {tr.name && (
                        <span className="text-xs text-gray-400 ml-1">({tr.name})</span>
                      )}
                    </div>
                  )
                })}
              </div>
            )}
          </div>
        </div>
      )}
    </Modal>
  )
}

// --- Workflow Editor Modal ---

function WorkflowEditorModal({
  projectKey,
  workflowId,
  onClose,
  onSuccess,
}: {
  projectKey: string
  workflowId: string | null
  onClose: () => void
  onSuccess: (msg: string) => void
}) {
  const { t } = useTranslation()
  const { data: existingWorkflow } = useProjectWorkflowDetail(projectKey, workflowId ?? '')
  const { data: availableStatuses } = useAvailableStatuses(projectKey)
  const createMutation = useCreateProjectWorkflow(projectKey)
  const updateMutation = useUpdateProjectWorkflow(projectKey)

  const isEdit = !!workflowId

  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [agentMovesItems, setAgentMovesItems] = useState(false)
  const [mergedStatus, setMergedStatus] = useState('')
  const [statuses, setStatuses] = useState<StatusDraft[]>([])
  const [transitions, setTransitions] = useState<TransitionDraft[]>([])
  const [initialized, setInitialized] = useState(false)
  const [validationError, setValidationError] = useState('')

  // Initialize from existing workflow when editing
  if (isEdit && existingWorkflow && !initialized) {
    setName(existingWorkflow.name)
    setDescription(existingWorkflow.description ?? '')
    setAgentMovesItems(existingWorkflow.agent_moves_items)
    setMergedStatus(existingWorkflow.merged_status ?? '')
    setStatuses(
      existingWorkflow.statuses.map((s) => ({
        name: s.name,
        display_name: s.display_name,
        category: s.category,
        position: s.position,
      }))
    )
    setTransitions(
      existingWorkflow.transitions.map((tr) => ({
        from_status: tr.from_status,
        to_status: tr.to_status,
        name: tr.name ?? '',
      }))
    )
    setInitialized(true)
  }

  // Group available statuses by category
  function addTransition() {
    if (statuses.length < 2) return
    setTransitions([...transitions, { from_status: statuses[0].name, to_status: statuses[1].name, name: '' }])
  }

  function removeTransition(idx: number) {
    setTransitions(transitions.filter((_, i) => i !== idx))
  }

  function updateTransition(idx: number, field: keyof TransitionDraft, value: string) {
    setTransitions(transitions.map((tr, i) => (i === idx ? { ...tr, [field]: value } : tr)))
  }

  function handleSave() {
    setValidationError('')

    if (!name.trim()) {
      setValidationError(t('workflows.nameRequired'))
      return
    }
    if (statuses.length === 0) {
      setValidationError(t('workflows.statusRequired'))
      return
    }
    const blankName = firstBlankDisplayName(statuses)
    if (blankName) {
      setValidationError(t('workflows.displayNameRequired', { name: blankName }))
      return
    }
    const hasTodo = statuses.some((s) => s.category === 'todo')
    if (!hasTodo) {
      setValidationError(t('workflows.todoStatusRequired'))
      return
    }

    // Check for duplicate transitions
    const seenTransitions = new Set<string>()
    for (const tr of transitions) {
      const key = `${tr.from_status}->${tr.to_status}`
      if (seenTransitions.has(key)) {
        const fromLabel = statusLabel(t, tr.from_status, statuses)
        const toLabel = statusLabel(t, tr.to_status, statuses)
        setValidationError(t('workflows.duplicateTransition', { from: fromLabel, to: toLabel }))
        return
      }
      seenTransitions.add(key)
    }

    // Ensure position 0 is a todo status
    const sortedStatuses = [...statuses].sort((a, b) => a.position - b.position)
    if (sortedStatuses[0]?.category !== 'todo') {
      // Re-order so first todo is at position 0
      const todoIdx = sortedStatuses.findIndex((s) => s.category === 'todo')
      if (todoIdx > 0) {
        const [todoStatus] = sortedStatuses.splice(todoIdx, 1)
        sortedStatuses.unshift(todoStatus)
      }
    }
    const reindexedStatuses = sortedStatuses.map((s, i) => ({ ...s, position: i }))

    const input = {
      name: name.trim(),
      description: description.trim() || undefined,
      ...agentSettingsInput(agentMovesItems, mergedStatus),
      statuses: reindexedStatuses.map((s) => ({
        name: s.name,
        display_name: s.display_name.trim(),
        category: s.category,
        position: s.position,
        color: null,
      })),
      transitions: transitions.map((tr) => ({
        from_status: tr.from_status,
        to_status: tr.to_status,
        name: tr.name.trim() || null,
      })),
    }

    if (isEdit && workflowId) {
      updateMutation.mutate(
        { workflowId, input },
        {
          onSuccess: (data) => {
            onSuccess(data.id)
            onClose()
          },
          onError: (err) => {
            setValidationError(getLocalizedError(err, t, 'workflows.updateError'))
          },
        },
      )
    } else {
      createMutation.mutate(input, {
        onSuccess: (data) => {
          onSuccess(data.id)
          onClose()
        },
        onError: (err) => {
          setValidationError(getLocalizedError(err, t, 'workflows.createError'))
        },
      })
    }
  }

  const isPending = createMutation.isPending || updateMutation.isPending

  return (
    <Modal
      open
      onClose={onClose}
      title={isEdit ? t('workflows.editWorkflow') : t('workflows.createWorkflow')}
      className="!max-w-2xl overflow-x-hidden"
    >
      <div className="space-y-5">
        {/* Name */}
        <Input
          label={t('workflows.workflowName')}
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder={t('workflows.namePlaceholder')}
        />

        {/* Description */}
        <div>
          <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">
            {t('common.description')}
          </label>
          <textarea
            rows={2}
            className="block w-full rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-3 py-2 text-sm shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
            placeholder={t('workflows.descriptionPlaceholder')}
          />
        </div>

        {/* Agent settings */}
        <WorkflowAgentSettings
          agentMovesItems={agentMovesItems}
          mergedStatus={mergedStatus}
          statuses={statuses}
          onChange={(next) => {
            setAgentMovesItems(next.agentMovesItems)
            setMergedStatus(next.mergedStatus)
          }}
        />

        {/* Status Selection */}
        <div>
          <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-2">
            {t('workflows.selectStatuses')}
          </label>
          <WorkflowStatusesEditor
            statuses={statuses}
            transitions={transitions}
            pool={availableStatuses}
            opened={existingWorkflow?.statuses ?? []}
            onChange={(next) => {
              setStatuses(next.statuses)
              setMergedStatus((merged) => keptMergedStatus(merged, next.statuses.map((s) => s.name)))
              setTransitions(next.transitions)
            }}
          />
        </div>

        {/* Transitions */}
        <div>
          <div className="flex items-center justify-between mb-2">
            <label className="block text-sm font-medium text-gray-700 dark:text-gray-300">
              {t('workflows.transitions')}
            </label>
            <Button
              variant="ghost"
              size="sm"
              onClick={addTransition}
              disabled={statuses.length < 2}
            >
              <Plus className="h-3.5 w-3.5 mr-1" />
              {t('workflows.addTransition')}
            </Button>
          </div>

          {transitions.length === 0 ? (
            <p className="text-sm text-gray-500 dark:text-gray-400">{t('workflows.noTransitionsYet')}</p>
          ) : (
            <div className="space-y-4 sm:space-y-2">
              {transitions.map((tr, idx) => (
                // On a phone the two statuses take a line of their own, so that both can be read.
                <div key={idx} className="flex flex-wrap items-center gap-2 sm:flex-nowrap">
                  <select
                    aria-label={t('workflows.fromStatus')}
                    className="min-w-0 flex-1 basis-[40%] sm:basis-0 rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-2 py-1.5 text-xs shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500"
                    value={tr.from_status}
                    onChange={(e) => updateTransition(idx, 'from_status', e.target.value)}
                  >
                    {statuses.map((s) => (
                      <option key={s.name} value={s.name}>{statusText(t, s.name, s.display_name)}</option>
                    ))}
                  </select>
                  <ArrowRight className="h-3.5 w-3.5 text-gray-400 shrink-0" />
                  <select
                    aria-label={t('workflows.toStatus')}
                    className="min-w-0 flex-1 basis-[40%] sm:basis-0 rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-2 py-1.5 text-xs shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500"
                    value={tr.to_status}
                    onChange={(e) => updateTransition(idx, 'to_status', e.target.value)}
                  >
                    {statuses.map((s) => (
                      <option key={s.name} value={s.name}>{statusText(t, s.name, s.display_name)}</option>
                    ))}
                  </select>
                  <input
                    type="text"
                    className="min-w-0 flex-1 basis-1/2 sm:flex-none sm:basis-auto sm:w-28 rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-2 py-1.5 text-xs shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500"
                    placeholder={t('workflows.transitionName')}
                    value={tr.name}
                    onChange={(e) => updateTransition(idx, 'name', e.target.value)}
                  />
                  <button
                    type="button"
                    aria-label={t('common.remove')}
                    className="text-gray-400 hover:text-red-500 p-1"
                    onClick={() => removeTransition(idx)}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              ))}
            </div>
          )}
        </div>

        {/* Beside the buttons: the top of this long form is scrolled away when Save is pressed. */}
        {validationError && <p className="text-sm text-red-600 dark:text-red-400">{validationError}</p>}

        {/* Actions */}
        <div className="flex justify-end gap-2 pt-2 border-t border-gray-200 dark:border-gray-700">
          <Button variant="secondary" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button onClick={handleSave} disabled={isPending}>
            {isPending ? t('common.saving') : isEdit ? t('common.save') : t('common.create')}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
