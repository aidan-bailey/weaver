import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { ciKeys } from '@/hooks/useCIRuns'
import { getSystemSettings, getSystemSetting, setSystemSetting, deleteSystemSetting, getPublicSettings, getSMTPConfig, setSMTPConfig, testSMTPConfig, getModelProvider, setModelProvider, deleteModelProvider, getOAuthConfig, setOAuthConfig, getIssueSyncSettings, setIssueSyncSettings, getCISyncSettings, saveCISyncSettings, resetCISyncSettings } from '@/api/systemSettings'
import type { SMTPConfig, ModelProviderConfig, OAuthProviderConfig, IssueSyncSettings, CISyncSettings } from '@/api/systemSettings'

export function useSystemSettings() {
  return useQuery({
    queryKey: ['system-settings'],
    queryFn: getSystemSettings,
  })
}

export function useSystemSetting<T = unknown>(key: string) {
  return useQuery({
    queryKey: ['system-settings', key],
    queryFn: async () => {
      const setting = await getSystemSetting(key)
      return setting.value as T
    },
    enabled: !!key,
  })
}

export function useSetSystemSetting() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ key, value }: { key: string; value: unknown }) =>
      setSystemSetting(key, value),
    onMutate: async ({ key, value }) => {
      await qc.cancelQueries({ queryKey: ['public-settings'] })
      const previous = qc.getQueryData<Record<string, unknown>>(['public-settings'])
      if (previous) {
        qc.setQueryData(['public-settings'], { ...previous, [key]: value })
      }
      return { previous }
    },
    onError: (_err, _vars, context) => {
      if (context?.previous) {
        qc.setQueryData(['public-settings'], context.previous)
      }
    },
    onSettled: (_data, _err, { key }) => {
      qc.invalidateQueries({ queryKey: ['system-settings'] })
      qc.invalidateQueries({ queryKey: ['system-settings', key] })
      qc.invalidateQueries({ queryKey: ['public-settings'] })
    },
  })
}

export function useDeleteSystemSetting() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (key: string) => deleteSystemSetting(key),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['system-settings'] })
      qc.invalidateQueries({ queryKey: ['public-settings'] })
    },
  })
}

export function usePublicSettings() {
  return useQuery({
    queryKey: ['public-settings'],
    queryFn: getPublicSettings,
    staleTime: 5 * 60 * 1000,
  })
}

export function useSMTPConfig() {
  return useQuery({
    queryKey: ['system-settings', 'smtp_config'],
    queryFn: getSMTPConfig,
  })
}

export function useSetSMTPConfig() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (config: SMTPConfig) => setSMTPConfig(config),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['system-settings', 'smtp_config'] })
    },
  })
}

export function useTestSMTP() {
  return useMutation({
    mutationFn: () => testSMTPConfig(),
  })
}

export function useModelProvider() {
  return useQuery({
    queryKey: ['system-settings', 'model_provider'],
    queryFn: getModelProvider,
  })
}

export function useSetModelProvider() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (config: ModelProviderConfig) => setModelProvider(config),
    // The PUT answers in the GET's shape: seed the cache with it, and return the
    // refetch so mutateAsync resolves with fresh data and the card never rebuilds
    // its draft from the stale config.
    onSuccess: (data) => {
      qc.setQueryData(['system-settings', 'model_provider'], data)
      return qc.invalidateQueries({ queryKey: ['system-settings', 'model_provider'] })
    },
  })
}

export function useDeleteModelProvider() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => deleteModelProvider(),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['system-settings', 'model_provider'] }),
  })
}

export function useOAuthConfig(provider: string) {
  return useQuery({
    queryKey: ['system-settings', 'oauth_config', provider],
    queryFn: () => getOAuthConfig(provider),
    enabled: !!provider,
  })
}

export function useSetOAuthConfig(provider: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (config: OAuthProviderConfig) => setOAuthConfig(provider, config),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['system-settings', 'oauth_config', provider] })
      qc.invalidateQueries({ queryKey: ['public-settings'] })
    },
  })
}

export const issueSyncSettingsKey = ['system-settings', 'github_issue_sync'] as const

export function useIssueSyncSettings() {
  return useQuery({
    queryKey: issueSyncSettingsKey,
    queryFn: getIssueSyncSettings,
  })
}

/** On success writes the saved values into the settings query and refetches every project's issue queries, whose `sync_enabled` may have changed. */
export function useSetIssueSyncSettings() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (settings: IssueSyncSettings) => setIssueSyncSettings(settings),
    onSuccess: (saved) => {
      qc.setQueryData(issueSyncSettingsKey, saved)
      qc.invalidateQueries({
        queryKey: ['projects'],
        predicate: (query) => query.queryKey[2] === 'issues',
      })
    },
  })
}

export const ciSyncSettingsKey = ['system-settings', 'github_ci_sync'] as const

export function useCISyncSettings() {
  return useQuery({
    queryKey: ciSyncSettingsKey,
    queryFn: getCISyncSettings,
  })
}

/** On success writes the saved values into the settings query and refetches the CI queries, whose `sync_enabled` may have changed. */
export function useSaveCISyncSettings() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (settings: CISyncSettings) => saveCISyncSettings(settings),
    onSuccess: (saved) => {
      qc.setQueryData(ciSyncSettingsKey, saved)
      qc.invalidateQueries({ queryKey: ciKeys.all })
    },
  })
}

/** On success refetches the settings (now the environment's) and the CI queries; the refetch is awaited, so the form never shows the old values. */
export function useResetCISyncSettings() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => resetCISyncSettings(),
    onSuccess: async () => {
      qc.invalidateQueries({ queryKey: ciKeys.all })
      await qc.invalidateQueries({ queryKey: ciSyncSettingsKey })
    },
  })
}
