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

function isProjectLabelsOrItems(query: Query): boolean {
  const key = projectKeyTail(query.queryKey)
  return key[0] === 'projects' && (key[key.length - 1] === 'labels' || key[2] === 'items')
}

/** Everything a label edit can change: the collections, project label lists, and the items that show a chip. */
function invalidateLabelViews(qc: QueryClient) {
  return Promise.all([
    qc.invalidateQueries({ queryKey: LABELS_KEY }),
    qc.invalidateQueries({ predicate: isProjectLabelsOrItems }),
    qc.invalidateQueries({ queryKey: ['global', 'items'] }),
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
