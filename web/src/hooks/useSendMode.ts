import { useSyncExternalStore } from 'react'
import { usePreference, useSetPreference } from '@/hooks/usePreferences'
import { parseSendMode, SEND_MODE_PREFERENCE, type ChatSendMode } from '@/utils/sendMode'
import { getChosenSendMode, setChosenSendMode, subscribeChosenSendMode } from '@/utils/sendModeStore'

/** The person's default send mode, which every chat reads. */
export function useSendMode(): { mode: ChatSendMode; setMode: (m: ChatSendMode) => void } {
  const { data } = usePreference(SEND_MODE_PREFERENCE)
  const save = useSetPreference()
  // The saved value is read straight back, before the preferences are refetched.
  const chosen = useSyncExternalStore(subscribeChosenSendMode, getChosenSendMode)
  const setMode = (mode: ChatSendMode) => {
    setChosenSendMode(mode)
    save.mutate({ key: SEND_MODE_PREFERENCE, value: mode })
  }
  return { mode: chosen ?? parseSendMode(data), setMode }
}
