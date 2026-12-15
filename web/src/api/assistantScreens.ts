import { api } from './client'
import type { AssistantScreen } from './assistantTypes'

interface DataResponse<T> {
  data: T
}

function screensPath(conv: string): string {
  return `/assistant/conversations/${encodeURIComponent(conv)}/screens`
}

/** GET /assistant/conversations/:id/screens: the chat's screens, oldest first, without their HTML. */
export async function listAssistantScreens(conv: string): Promise<AssistantScreen[]> {
  const res = await api.get<DataResponse<AssistantScreen[]>>(screensPath(conv))
  return res.data.data
}

/** GET /assistant/conversations/:id/screens/:screenId: one screen, with its HTML. */
export async function getAssistantScreen(conv: string, screen: string): Promise<AssistantScreen> {
  const res = await api.get<DataResponse<AssistantScreen>>(`${screensPath(conv)}/${encodeURIComponent(screen)}`)
  return res.data.data
}
