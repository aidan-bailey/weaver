import { useQuery } from '@tanstack/react-query'
import { getPushConfig } from '@/api/push'

/** The server's Web Push public key, fetched before any tap so the tap can ask for permission first thing. */
export function usePushConfig(enabled = true) {
  return useQuery({
    queryKey: ['push-config'],
    queryFn: getPushConfig,
    enabled,
    staleTime: Infinity,
  })
}
