import { useState, useEffect } from 'react'
import { usePreference, useSetPreference } from '@/hooks/usePreferences'
import type { RefreshInterval } from '@/components/ui/RefreshButton'

const PREFERENCE_KEY = 'workitems_refresh_interval'

/** The items pages' auto-refresh interval, read from and saved to the `workitems_refresh_interval` preference. */
export function useRefreshInterval(): { refreshInterval: RefreshInterval; setRefreshInterval: (v: RefreshInterval) => void } {
  const { data: refreshIntervalPref } = usePreference<number>(PREFERENCE_KEY)
  const setPreferenceMutation = useSetPreference()
  const [refreshInterval, setRefreshIntervalState] = useState<RefreshInterval>(0)
  useEffect(() => {
    if (refreshIntervalPref != null) setRefreshIntervalState(refreshIntervalPref as RefreshInterval)
  }, [refreshIntervalPref])

  function setRefreshInterval(v: RefreshInterval) {
    setRefreshIntervalState(v)
    setPreferenceMutation.mutate({ key: PREFERENCE_KEY, value: v })
  }

  return { refreshInterval, setRefreshInterval }
}
