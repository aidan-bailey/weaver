import type { IssueSyncSettings } from '@/api/systemSettings'
import { formatSyncMinutes, SYNC_MINUTES_RANGE, syncMinutesToSeconds } from '@/utils/syncMinutes'

/** The issue sync settings as the card's fields hold them: text for the two intervals, in minutes. */
export interface IssueSyncForm {
  enabled: boolean
  interval: string
  anonInterval: string
}

/** The field whose text is not a number of minutes in range. */
export type IssueSettingsError = 'interval' | 'anonInterval'

/** The form for the server's settings. */
export function issueSettingsToForm(settings: IssueSyncSettings): IssueSyncForm {
  return {
    enabled: settings.enabled,
    interval: formatSyncMinutes(settings.interval_seconds),
    anonInterval: formatSyncMinutes(settings.anon_interval_seconds),
  }
}

/** The first field the API would refuse, or null. */
export function issueSettingsError(form: IssueSyncForm): IssueSettingsError | null {
  if (syncMinutesToSeconds(form.interval, SYNC_MINUTES_RANGE) === null) return 'interval'
  if (syncMinutesToSeconds(form.anonInterval, SYNC_MINUTES_RANGE) === null) return 'anonInterval'
  return null
}

/**
 * The settings to send for the form, or null while it has an error. An interval is minutes × 60, except while its
 * field still shows what `base` (the server's settings) produced: then the server's own seconds are kept.
 */
export function issueFormToSettings(form: IssueSyncForm, base?: IssueSyncSettings): IssueSyncSettings | null {
  const interval = syncMinutesToSeconds(form.interval, SYNC_MINUTES_RANGE, base?.interval_seconds)
  const anon = syncMinutesToSeconds(form.anonInterval, SYNC_MINUTES_RANGE, base?.anon_interval_seconds)
  if (interval === null || anon === null) return null
  return { enabled: form.enabled, interval_seconds: interval, anon_interval_seconds: anon }
}
