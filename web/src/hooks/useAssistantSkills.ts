import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  assistantSkillsApi,
  type AssistantSkillInput,
  type SkillScopeRef,
} from '@/api/assistantSkills'

/**
 * Root of every skill query. The management lists, versions and the picker's
 * in-effect list all sit under it, so one invalidation on it refreshes the
 * picker after a skill is created, edited, deleted or restored in this tab.
 */
export const ASSISTANT_SKILLS_KEY = ['assistant-skills'] as const

export function assistantSkillsKey(ref: SkillScopeRef) {
  return [...ASSISTANT_SKILLS_KEY, 'list', ref] as const
}

export function skillsInEffectKey(namespace?: string, projectKey?: string) {
  return [...ASSISTANT_SKILLS_KEY, 'in-effect', namespace ?? null, projectKey ?? null] as const
}

function skillVersionsKey(id: string) {
  return [...ASSISTANT_SKILLS_KEY, 'versions', id] as const
}

export function useAssistantSkills(ref: SkillScopeRef) {
  return useQuery({
    queryKey: assistantSkillsKey(ref),
    queryFn: () => assistantSkillsApi.list(ref),
  })
}

export function useAssistantSkillVersions(id: string | undefined) {
  return useQuery({
    queryKey: skillVersionsKey(id ?? ''),
    queryFn: () => assistantSkillsApi.versions(id!),
    enabled: !!id,
  })
}

export function useAssistantSkillVersion(id: string | undefined, version: number | undefined) {
  return useQuery({
    queryKey: [...skillVersionsKey(id ?? ''), version ?? null] as const,
    queryFn: () => assistantSkillsApi.version(id!, version!),
    enabled: !!id && version !== undefined,
  })
}

/** The skills the picker offers in this page context; `enabled` gates the request (the assistant is admin-only). */
export function useSkillsInEffect(namespace: string | undefined, projectKey: string | undefined, enabled: boolean) {
  return useQuery({
    queryKey: skillsInEffectKey(namespace, projectKey),
    queryFn: () => assistantSkillsApi.inEffect(namespace, projectKey),
    enabled,
  })
}

// The mutations below take the scope their caller manages, so every caller
// passes it the same way, but they refresh by the root key: a change under one
// scope can alter the picker for another (a project skill shadows a global one).

export function useCreateAssistantSkill(ref: SkillScopeRef) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (input: AssistantSkillInput) => assistantSkillsApi.create(ref, input),
    onSettled: () => qc.invalidateQueries({ queryKey: ASSISTANT_SKILLS_KEY }),
  })
}

// eslint-disable-next-line @typescript-eslint/no-unused-vars -- see the note above
export function useUpdateAssistantSkill(_ref: SkillScopeRef) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, patch }: { id: string; patch: Partial<AssistantSkillInput> }) =>
      assistantSkillsApi.update(id, patch),
    onSettled: () => qc.invalidateQueries({ queryKey: ASSISTANT_SKILLS_KEY }),
  })
}

// eslint-disable-next-line @typescript-eslint/no-unused-vars -- see the note above
export function useDeleteAssistantSkill(_ref: SkillScopeRef) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => assistantSkillsApi.remove(id),
    onSettled: () => qc.invalidateQueries({ queryKey: ASSISTANT_SKILLS_KEY }),
  })
}

// eslint-disable-next-line @typescript-eslint/no-unused-vars -- see the note above
export function useRestoreAssistantSkill(_ref: SkillScopeRef) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, version }: { id: string; version: number }) => assistantSkillsApi.restore(id, version),
    onSettled: () => qc.invalidateQueries({ queryKey: ASSISTANT_SKILLS_KEY }),
  })
}
