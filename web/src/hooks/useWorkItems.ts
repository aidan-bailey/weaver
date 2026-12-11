import { useQuery, useMutation, useQueryClient, type QueryClient } from '@tanstack/react-query'
import { labelsApi } from '@/api/labels'
import type { LabelChange } from '@/api/labelTypes'
import { LABELS_KEY } from '@/hooks/useLabels'
import {
  listWorkItems,
  getWorkItem,
  createWorkItem,
  updateWorkItem,
  deleteWorkItem,
  listComments,
  createComment,
  createInlineComment,
  updateComment,
  deleteComment,
  listDescriptionRevisions,
  getDescriptionRevision,
  type CreateInlineCommentInput,
  listRelations,
  createRelation,
  splitWorkItem,
  deleteRelation,
  listEvents,
  listAttachments,
  uploadAttachment,
  updateAttachmentComment,
  deleteAttachment,
  type WorkItemFilter,
  type CreateWorkItemInput,
  type UpdateWorkItemInput,
  listTimeEntries,
  createTimeEntry,
  updateTimeEntry,
  deleteTimeEntry,
  type CreateTimeEntryInput,
  type UpdateTimeEntryInput,
  listWatchers,
  addWatcher,
  removeWatcher,
  toggleWatch,
  listWatchedItemIDs,
  listWatchedItems,
  type WorkItemFilter as WIF,
  listSubItems,
  createSubItem,
  linkSubItem,
  createSubItemFromCheckbox,
  reorderSubItems,
  unlinkSubItem,
  type CreateSubItemInput,
  type LinkSubItemInput,
  type CreateSubItemFromCheckboxInput,
  type SplitItemInput,
} from '@/api/workitems'
import type { WorkItemWarning } from '@/utils/dependencies'
import { namespacedKey } from '@/utils/namespacedKey'
import { transitionActionWarnings } from '@/utils/transitionWarnings'

export function useWorkItems(projectKey: string, filter: WorkItemFilter = {}, refetchInterval?: number, enabled = true) {
  return useQuery({
    queryKey: ['projects', projectKey, 'items', filter],
    queryFn: () => listWorkItems(projectKey, filter),
    enabled: !!projectKey && enabled,
    refetchInterval: refetchInterval || undefined,
  })
}

export function useWorkItem(projectKey: string, itemNumber: number, namespace?: string) {
  return useQuery({
    queryKey: namespacedKey(['projects', projectKey, 'items', itemNumber], namespace),
    queryFn: () => getWorkItem(projectKey, itemNumber, namespace),
    enabled: !!projectKey && itemNumber > 0,
  })
}

export function useCreateWorkItem(projectKey: string, namespaceSlug?: string) {
  const qc = useQueryClient()
  return useMutation({
    // `namespaceSlug` is required when the target project lives in a namespace
    // other than the currently active one — e.g. the cross-namespace picker in
    // the Inbox "New Item" modal.
    mutationFn: (input: CreateWorkItemInput) => createWorkItem(projectKey, input, namespaceSlug),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items'] })
    },
  })
}

/**
 * Refetches an item after an update: its own queries, and unless `itemOnly`
 * its project's lists and the cross-project lists. Pass the item's namespace
 * when it isn't the active one. Resolves once the active queries it marks
 * have refetched, whether or not the refetches succeed.
 */
export function invalidateWorkItemQueries(
  qc: QueryClient,
  projectKey: string,
  itemNumber: number,
  namespace?: string,
  opts?: { itemOnly?: boolean },
): Promise<void> {
  const item = qc.invalidateQueries({ queryKey: namespacedKey(['projects', projectKey, 'items', itemNumber], namespace) })
  if (opts?.itemOnly) return item
  return Promise.all([
    item,
    qc.invalidateQueries({ queryKey: namespacedKey(['projects', projectKey, 'items'], namespace) }),
    qc.invalidateQueries({ queryKey: ['global', 'items'] }),
  ]).then(() => undefined)
}

export function useUpdateWorkItem(projectKey: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ itemNumber, input }: { itemNumber: number; input: UpdateWorkItemInput }) =>
      updateWorkItem(projectKey, itemNumber, input),
    // Not returned: the mutation settles without waiting for the refetches.
    onSuccess: (_data, vars) => {
      void invalidateWorkItemQueries(qc, projectKey, vars.itemNumber)
    },
    onError: (_err, vars) => {
      void invalidateWorkItemQueries(qc, projectKey, vars.itemNumber, undefined, { itemOnly: true })
    },
  })
}

export function useDeleteWorkItem(projectKey: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (itemNumber: number) => deleteWorkItem(projectKey, itemNumber),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items'] })
    },
  })
}

export interface BulkUpdateFailure {
  itemNumber: number
  displayId?: string
  message: string
  error?: unknown
}

export interface BulkUpdateResult {
  succeeded: number
  failed: BulkUpdateFailure[]
  /** Transition actions that failed after a successful status change, one entry per failed action. */
  warnings: { itemNumber: number; displayId?: string; warning: WorkItemWarning }[]
}

/** One item of a bulk update: a field change, or a label change (which takes the place of the field change). */
export interface BulkUpdate {
  itemNumber: number
  displayId?: string
  input?: UpdateWorkItemInput
  labels?: LabelChange
}

export function useBulkUpdateWorkItems(projectKey: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: async (updates: BulkUpdate[]): Promise<BulkUpdateResult> => {
      const result: BulkUpdateResult = { succeeded: 0, failed: [], warnings: [] }
      for (const { itemNumber, displayId, input, labels } of updates) {
        try {
          if (labels) {
            // A label change runs no transition actions, so it has no warnings.
            await labelsApi.changeItemLabels(projectKey, itemNumber, labels)
            result.succeeded++
            continue
          }
          const updated = await updateWorkItem(projectKey, itemNumber, input ?? {})
          result.succeeded++
          for (const warning of transitionActionWarnings(updated.warnings)) {
            result.warnings.push({ itemNumber, displayId, warning })
          }
        } catch (err) {
          const data = (err as { response?: { data?: { error?: { message?: string }; message?: string } } })?.response?.data
          const msg = data?.error?.message ?? data?.message ?? 'Unknown error'
          result.failed.push({ itemNumber, displayId, message: msg, error: err })
        }
      }
      return result
    },
    onSuccess: (_result, updates) => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items'] })
      if (updates.some((u) => u.labels)) {
        // A label's item count changes with every attach and detach.
        qc.invalidateQueries({ queryKey: ['global', 'items'] })
        qc.invalidateQueries({ queryKey: LABELS_KEY })
        qc.invalidateQueries({ queryKey: ['projects', projectKey, 'labels'] })
      }
    },
  })
}

// --- Comment hooks ---

/** The item's comments; `namespace` (the item's, when it isn't the active one) widens the key. */
export function useComments(projectKey: string, itemNumber: number, namespace?: string) {
  return useQuery({
    queryKey: namespacedKey(['projects', projectKey, 'items', itemNumber, 'comments'], namespace),
    queryFn: () => listComments(projectKey, itemNumber, namespace),
    enabled: !!projectKey && itemNumber > 0,
  })
}

export function useCreateComment(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ body, visibility }: { body: string; visibility?: string }) =>
      createComment(projectKey, itemNumber, body, visibility),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'comments'] })
    },
  })
}

export function useUpdateComment(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ commentId, body, visibility }: { commentId: string; body: string; visibility?: string }) =>
      updateComment(projectKey, itemNumber, commentId, body, visibility),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'comments'] })
    },
  })
}

export function useDeleteComment(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (commentId: string) => deleteComment(projectKey, itemNumber, commentId),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'comments'] })
    },
  })
}

export function useCreateInlineComment(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (input: CreateInlineCommentInput) =>
      createInlineComment(projectKey, itemNumber, input),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'comments'] })
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'description-revisions'] })
    },
  })
}

export function useDescriptionRevisions(projectKey: string, itemNumber: number, enabled = true) {
  return useQuery({
    queryKey: ['projects', projectKey, 'items', itemNumber, 'description-revisions'],
    queryFn: () => listDescriptionRevisions(projectKey, itemNumber),
    enabled: enabled && !!projectKey && itemNumber > 0,
  })
}

export function useDescriptionRevision(projectKey: string, itemNumber: number, revId: string | null) {
  return useQuery({
    queryKey: ['projects', projectKey, 'items', itemNumber, 'description-revisions', revId],
    queryFn: () => getDescriptionRevision(projectKey, itemNumber, revId!),
    enabled: !!projectKey && itemNumber > 0 && !!revId,
  })
}

// --- Relation hooks ---

export function useRelations(projectKey: string, itemNumber: number) {
  return useQuery({
    queryKey: ['projects', projectKey, 'items', itemNumber, 'relations'],
    queryFn: () => listRelations(projectKey, itemNumber),
    enabled: !!projectKey && itemNumber > 0,
  })
}

/**
 * Refetches every project's item queries (lists, details, relations). A
 * blocking link changes `blocker_summary` on items on both sides, and the
 * other side may be in another project.
 */
function invalidateAllItemQueries(qc: ReturnType<typeof useQueryClient>) {
  return qc.invalidateQueries({ predicate: (q) => q.queryKey[0] === 'projects' && q.queryKey[2] === 'items' })
}

export function useCreateRelation(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ targetDisplayId, relationType }: { targetDisplayId: string; relationType: string }) =>
      createRelation(projectKey, itemNumber, targetDisplayId, relationType),
    onSuccess: () => invalidateAllItemQueries(qc),
  })
}

/** useSplitWorkItem splits the item; it refreshes the project's items, which covers this item's relations, repositories and agent session. */
export function useSplitWorkItem(projectKey: string, itemNumber: number, namespace?: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (items: SplitItemInput[]) => splitWorkItem(projectKey, itemNumber, items, namespace),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: namespacedKey(['projects', projectKey, 'items'], namespace) })
    },
  })
}

export function useDeleteRelation(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (relationId: string) => deleteRelation(projectKey, itemNumber, relationId),
    onSuccess: () => invalidateAllItemQueries(qc),
  })
}

// --- Event hooks ---

export function useEvents(projectKey: string, itemNumber: number) {
  return useQuery({
    queryKey: ['projects', projectKey, 'items', itemNumber, 'events'],
    queryFn: () => listEvents(projectKey, itemNumber),
    enabled: !!projectKey && itemNumber > 0,
  })
}

// --- Attachment hooks ---

export function useAttachments(projectKey: string, itemNumber: number) {
  return useQuery({
    queryKey: ['projects', projectKey, 'items', itemNumber, 'attachments'],
    queryFn: () => listAttachments(projectKey, itemNumber),
    enabled: !!projectKey && itemNumber > 0,
  })
}

export function useUploadAttachment(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ file, comment }: { file: File; comment?: string }) =>
      uploadAttachment(projectKey, itemNumber, file, comment),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'attachments'] })
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'events'] })
    },
  })
}

export function useUpdateAttachmentComment(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ attachmentId, comment }: { attachmentId: string; comment: string }) =>
      updateAttachmentComment(projectKey, itemNumber, attachmentId, comment),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'attachments'] })
    },
  })
}

export function useDeleteAttachment(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (attachmentId: string) =>
      deleteAttachment(projectKey, itemNumber, attachmentId),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'attachments'] })
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'events'] })
    },
  })
}

// --- Time entry hooks ---

export function useTimeEntries(projectKey: string, itemNumber: number) {
  return useQuery({
    queryKey: ['projects', projectKey, 'items', itemNumber, 'timeEntries'],
    queryFn: () => listTimeEntries(projectKey, itemNumber),
    enabled: !!projectKey && itemNumber > 0,
  })
}

export function useCreateTimeEntry(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (input: CreateTimeEntryInput) =>
      createTimeEntry(projectKey, itemNumber, input),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'timeEntries'] })
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'events'] })
    },
  })
}

export function useUpdateTimeEntry(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ entryId, input }: { entryId: string; input: UpdateTimeEntryInput }) =>
      updateTimeEntry(projectKey, itemNumber, entryId, input),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'timeEntries'] })
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'events'] })
    },
  })
}

export function useDeleteTimeEntry(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (entryId: string) =>
      deleteTimeEntry(projectKey, itemNumber, entryId),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'timeEntries'] })
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'events'] })
    },
  })
}

// --- Watcher hooks ---

export function useWatchers(projectKey: string, itemNumber: number) {
  return useQuery({
    queryKey: ['projects', projectKey, 'items', itemNumber, 'watchers'],
    queryFn: () => listWatchers(projectKey, itemNumber),
    enabled: !!projectKey && itemNumber > 0,
  })
}

export function useAddWatcher(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (userId: string) => addWatcher(projectKey, itemNumber, userId),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'watchers'] })
      qc.invalidateQueries({ queryKey: ['watchedItems'] })
    },
  })
}

export function useRemoveWatcher(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (userId: string) => removeWatcher(projectKey, itemNumber, userId),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'watchers'] })
      qc.invalidateQueries({ queryKey: ['watchedItems'] })
    },
  })
}

export function useToggleWatch(projectKey: string, itemNumber: number, namespaceSlug?: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => toggleWatch(projectKey, itemNumber, namespaceSlug),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'watchers'] })
      qc.invalidateQueries({ queryKey: ['watchedItems'] })
    },
  })
}

export function useWatchedItemIDs(projectKey?: string) {
  return useQuery({
    queryKey: ['watchedItems', projectKey ?? ''],
    queryFn: () => listWatchedItemIDs(projectKey),
  })
}

export function useWatchedItems(projectKeys: string[], filter: WIF = {}, refetchInterval?: number) {
  return useQuery({
    queryKey: ['watchedItems', 'list', projectKeys, filter],
    queryFn: () => listWatchedItems(projectKeys, filter),
    refetchInterval: refetchInterval || undefined,
  })
}

// --- Sub-item hooks ---

function invalidateSubItemQueries(
  qc: ReturnType<typeof useQueryClient>,
  projectKey: string,
  itemNumber: number,
) {
  qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber] })
  qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'sub-items'] })
  qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'events'] })
  qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items'] })
}

export function useSubItems(projectKey: string, itemNumber: number) {
  return useQuery({
    queryKey: ['projects', projectKey, 'items', itemNumber, 'sub-items'],
    queryFn: () => listSubItems(projectKey, itemNumber),
    enabled: !!projectKey && itemNumber > 0,
  })
}

export function useCreateSubItem(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (input: CreateSubItemInput) => createSubItem(projectKey, itemNumber, input),
    onSuccess: () => {
      invalidateSubItemQueries(qc, projectKey, itemNumber)
    },
  })
}

export function useLinkSubItem(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (input: LinkSubItemInput) => linkSubItem(projectKey, itemNumber, input),
    onSuccess: () => {
      invalidateSubItemQueries(qc, projectKey, itemNumber)
    },
  })
}

export function useCreateSubItemFromCheckbox(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (input: CreateSubItemFromCheckboxInput) =>
      createSubItemFromCheckbox(projectKey, itemNumber, input),
    onSuccess: () => {
      invalidateSubItemQueries(qc, projectKey, itemNumber)
    },
  })
}

export function useReorderSubItems(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (orderedIds: string[]) => reorderSubItems(projectKey, itemNumber, orderedIds),
    onSuccess: () => {
      invalidateSubItemQueries(qc, projectKey, itemNumber)
    },
  })
}

export function useUnlinkSubItem(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (childId: string) => unlinkSubItem(projectKey, itemNumber, childId),
    onSuccess: () => {
      invalidateSubItemQueries(qc, projectKey, itemNumber)
    },
  })
}
