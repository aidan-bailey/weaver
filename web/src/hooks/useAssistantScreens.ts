import { useQuery } from '@tanstack/react-query'
import { getAssistantScreen, listAssistantScreens } from '@/api/assistantScreens'

// Rooted at 'assistant' on purpose: useAssistantConversation's broad invalidation after a write tool or a
// turn spares the assistant's own keys, and a screen list or a screen needs no refetch from it. (A screen
// never changes; the list is refetched by the stream's show_screen finish.)

export const assistantScreensKey = (conv: string) => ['assistant', 'screens', conv] as const
export const assistantScreenKey = (conv: string, screen: string) => ['assistant', 'screen', conv, screen] as const

/** The chat's screens, oldest first; `enabled` holds only while the dock shows a chat whose agent has screens. */
export function useAssistantScreens(conv: string | null, enabled: boolean) {
  return useQuery({
    queryKey: assistantScreensKey(conv ?? ''),
    queryFn: () => listAssistantScreens(conv!),
    enabled: enabled && conv !== null,
  })
}

/** One screen with its HTML. A screen never changes, so it is read once. */
export function useAssistantScreen(conv: string | null, screen: string | null) {
  return useQuery({
    queryKey: assistantScreenKey(conv ?? '', screen ?? ''),
    queryFn: () => getAssistantScreen(conv!, screen!),
    enabled: conv !== null && screen !== null,
    staleTime: Infinity,
  })
}
