import { useMutation, useQuery, useQueryClient, type Query, type QueryClient } from '@tanstack/react-query'
import { labelsApi } from '@/api/labels'
import type { LabelChange, LabelInput, LabelScopeRef } from '@/api/labelTypes'
import { namespacedKey } from '@/utils/namespacedKey'

/** Root of every label collection's query key. */
export const LABELS_KEY = ['labels'] as const

function scopeKey(ref: LabelScopeRef): unknown[] {
  switch (ref.scope) {
    case 'global':
      return [...LABELS_KEY, 'global']
    case 'namespace':
      return [...LABELS_KEY, 'namespace', ref.namespace]
    case 'repository':
      return [...LABELS_KEY, 'repository', ref.namespace, ref.repositoryId]
    case 'project':
      return [...LABELS_KEY, 'project', ref.namespace ?? '', ref.projectKey]
  }
}

/** The labels of one scope. */
export function useLabels(ref: LabelScopeRef, enabled = true) {
  return useQuery({
    queryKey: scopeKey(ref),
    queryFn: () => labelsApi.list(ref),
    enabled,
  })
}

/** The project's own labels, under the project's keys so a project or namespace reset reaches them. */
export function useProjectLabels(projectKey: string, namespace?: string) {
  return useQuery({
    queryKey: namespacedKey(['projects', projectKey, 'labels'], namespace),
    queryFn: () => labelsApi.list({ scope: 'project', namespace, projectKey }),
    enabled: !!projectKey,
  })
}

/** A project key with its namespace widening (`['namespaces', slug, ...]`) taken off. */
function projectKeyTail(key: readonly unknown[]): readonly unknown[] {
  return key[0] === 'namespaces' ? key.slice(2) : key
}

/** A project's label lists, its items and its milestone stats (whose label counts show chips); one project's with `projectKey`. */
function isProjectLabelView(query: Query, projectKey?: string): boolean {
  const key = projectKeyTail(query.queryKey)
  if (key[0] !== 'projects' || (projectKey !== undefined && key[1] !== projectKey)) return false
  return key[key.length - 1] === 'labels' || key[2] === 'items' || (key[2] === 'milestones' && key[key.length - 1] === 'stats')
}

/** Everything a label edit can change: the collections, project label lists, and every view that shows a chip. */
function invalidateLabelViews(qc: QueryClient) {
  return Promise.all([
    qc.invalidateQueries({ queryKey: LABELS_KEY }),
    qc.invalidateQueries({ predicate: (q) => isProjectLabelView(q) }),
    qc.invalidateQueries({ queryKey: ['global', 'items'] }),
    qc.invalidateQueries({ queryKey: ['watchedItems'] }),
  ])
}

/**
 * Everything assigning or unassigning a repository changes for one project: which labels reach it
 * (its label lists, under either key) and, after an unassign strips them, its items' chips.
 */
export function invalidateProjectLabelReach(qc: QueryClient, projectKey: string) {
  return Promise.all([
    qc.invalidateQueries({
      predicate: (q) => q.queryKey[0] === LABELS_KEY[0] && q.queryKey[1] === 'project' && q.queryKey[3] === projectKey,
    }),
    qc.invalidateQueries({ predicate: (q) => isProjectLabelView(q, projectKey) }),
    qc.invalidateQueries({ queryKey: ['global', 'items'] }),
    qc.invalidateQueries({ queryKey: ['watchedItems'] }),
  ])
}

export function useCreateLabel(ref: LabelScopeRef) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (input: LabelInput) => labelsApi.create(ref, input),
    onSuccess: () => invalidateLabelViews(qc),
  })
}

export function useUpdateLabel() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, patch }: { id: string; patch: Partial<LabelInput> }) => labelsApi.update(id, patch),
    onSuccess: () => invalidateLabelViews(qc),
  })
}

export function useDeleteLabel() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => labelsApi.remove(id),
    onSuccess: () => invalidateLabelViews(qc),
  })
}

/** Attaches and detaches labels on one item, then refreshes the items that show it and the labels' item counts. */
export function useChangeItemLabels(projectKey: string, itemNumber: number, namespace?: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (change: LabelChange) => labelsApi.changeItemLabels(projectKey, itemNumber, change, namespace),
    onSuccess: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: namespacedKey(['projects', projectKey, 'items'], namespace) }),
        qc.invalidateQueries({ queryKey: ['global', 'items'] }),
        // A label's item count changes with every attach and detach.
        qc.invalidateQueries({ queryKey: LABELS_KEY }),
        qc.invalidateQueries({ queryKey: namespacedKey(['projects', projectKey, 'labels'], namespace) }),
      ]),
  })
}
