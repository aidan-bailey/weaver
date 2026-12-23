import { api } from './client'
import type { MarkedUser } from '@/utils/userKind'

export interface UserSearchResult extends MarkedUser {
  id: string
  email: string
  display_name: string
  global_role: string
  avatar_url?: string
  namespace_slugs?: string[]
}

export async function searchUsers(query: string) {
  const res = await api.get<{ data: UserSearchResult[] }>('/users', { params: { q: query } })
  return res.data.data
}
