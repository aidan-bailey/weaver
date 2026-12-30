import type { MessageBoxProps } from '@/components/chat/MessageBox'
import type { AssistantWaiting } from '@/hooks/useAssistantWaiting'
import { useSendMode } from '@/hooks/useSendMode'
import { assistantBox } from '@/utils/assistantBox'
import type { TranscriptState } from '@/utils/assistantTranscript'
import { CHAT_SEND_MODES, defaultSendMode } from '@/utils/sendMode'

/** `assistantBox` as the props of an assistant chat's message box: whether it is locked, its send modes and its Stop. */
export function useAssistantBox(
  state: TranscriptState | null,
  waits: Pick<AssistantWaiting, 'stop' | 'stopping'>,
  creating = false,
): Pick<MessageBoxProps, 'sendMenu' | 'stop'> & { busy: boolean } {
  const sendMode = useSendMode()
  const box = assistantBox(state, waits.stopping, creating)
  return {
    busy: box.busy,
    sendMenu: box.menu
      ? {
          modes: CHAT_SEND_MODES,
          defaultMode: defaultSendMode(sendMode.mode, CHAT_SEND_MODES),
          onDefaultChange: sendMode.setMode,
          idle: box.menu.idle,
        }
      : undefined,
    stop: box.stop ? { onStop: waits.stop, busy: box.stop.busy } : undefined,
  }
}
