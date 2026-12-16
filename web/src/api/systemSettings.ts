import { api } from './client'
import axios from 'axios'

export interface SystemSetting {
  key: string
  value: unknown
}

interface DataResponse<T> {
  data: T
}

export async function getSystemSettings(): Promise<SystemSetting[]> {
  const res = await api.get<DataResponse<SystemSetting[]>>('/admin/settings')
  return res.data.data ?? []
}

export async function getSystemSetting(key: string): Promise<SystemSetting> {
  const res = await api.get<DataResponse<SystemSetting>>(`/admin/settings/${key}`)
  return res.data.data
}

export async function setSystemSetting(key: string, value: unknown): Promise<SystemSetting> {
  const res = await api.put<DataResponse<SystemSetting>>(`/admin/settings/${key}`, { value })
  return res.data.data
}

export async function deleteSystemSetting(key: string): Promise<void> {
  await api.delete(`/admin/settings/${key}`)
}

export async function getPublicSettings(): Promise<Record<string, unknown>> {
  const res = await axios.get<DataResponse<Record<string, unknown>>>('/api/v1/settings/public')
  return res.data.data ?? {}
}

// SMTP Configuration

export interface SMTPConfig {
  enabled: boolean
  smtp_host: string
  smtp_port: number
  imap_host: string
  imap_port: number
  username: string
  password: string
  encryption: 'starttls' | 'tls' | 'none'
  from_address: string
  from_name: string
}

export async function getSMTPConfig(): Promise<SMTPConfig> {
  const res = await api.get<DataResponse<SMTPConfig>>('/admin/settings/smtp_config')
  return res.data.data
}

export async function setSMTPConfig(config: SMTPConfig): Promise<SMTPConfig> {
  const res = await api.put<DataResponse<SMTPConfig>>('/admin/settings/smtp_config', config)
  return res.data.data
}

export async function testSMTPConfig(): Promise<{ message: string }> {
  const res = await api.post<DataResponse<{ message: string }>>('/admin/settings/smtp_config/test')
  return res.data.data
}

// Model provider (the API key Weaver's own features use to call a language model)

export interface ModelProviderConfig {
  provider: string
  model: string
  base_url: string
  api_key: string
  key_unreadable?: boolean
}

export async function getModelProvider(): Promise<ModelProviderConfig> {
  const res = await api.get<DataResponse<ModelProviderConfig>>('/admin/settings/model_provider')
  return res.data.data
}

export async function setModelProvider(config: ModelProviderConfig): Promise<ModelProviderConfig> {
  const res = await api.put<DataResponse<ModelProviderConfig>>('/admin/settings/model_provider', config)
  return res.data.data
}

export async function deleteModelProvider(): Promise<void> {
  await api.delete('/admin/settings/model_provider')
}

// OAuth Provider Configuration

export interface OAuthProviderConfig {
  client_id: string
  client_secret: string
}

export async function getOAuthConfig(provider: string): Promise<OAuthProviderConfig> {
  const res = await api.get<DataResponse<OAuthProviderConfig>>(`/admin/settings/oauth_config/${provider}`)
  return res.data.data
}

export async function setOAuthConfig(provider: string, config: OAuthProviderConfig): Promise<OAuthProviderConfig> {
  const res = await api.put<DataResponse<OAuthProviderConfig>>(`/admin/settings/oauth_config/${provider}`, config)
  return res.data.data
}

// GitHub issue sync

/** The values in effect: the saved ones, else the environment's. Intervals are in seconds. */
export interface IssueSyncSettings {
  enabled: boolean
  interval_seconds: number
  anon_interval_seconds: number
}

export async function getIssueSyncSettings(): Promise<IssueSyncSettings> {
  const res = await api.get<DataResponse<IssueSyncSettings>>('/admin/settings/github_issue_sync')
  return res.data.data
}

export async function setIssueSyncSettings(settings: IssueSyncSettings): Promise<IssueSyncSettings> {
  const res = await api.put<DataResponse<IssueSyncSettings>>('/admin/settings/github_issue_sync', settings)
  return res.data.data
}

// GitHub CI sync

/** The values in effect: the saved ones, else the environment's. Intervals are in seconds. */
export interface CISyncSettings {
  enabled: boolean
  interval_seconds: number
  active_interval_seconds: number
  anon_interval_seconds: number
}

export async function getCISyncSettings(): Promise<CISyncSettings> {
  const res = await api.get<DataResponse<CISyncSettings>>('/admin/settings/github_ci_sync')
  return res.data.data
}

export async function saveCISyncSettings(settings: CISyncSettings): Promise<CISyncSettings> {
  const res = await api.put<DataResponse<CISyncSettings>>('/admin/settings/github_ci_sync', settings)
  return res.data.data
}

/** Deletes the saved settings, so the environment's values apply again. */
export async function resetCISyncSettings(): Promise<void> {
  await api.delete('/admin/settings/github_ci_sync')
}
