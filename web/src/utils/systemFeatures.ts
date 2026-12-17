// Pure logic for System Settings → Features.
import type { ModelProviderConfig } from '@/api/systemSettings'
import { keyStored } from '@/utils/modelProviderForm'

/**
 * Whether the waiting-chats judge has a model provider it can call: a saved key it can read.
 * Without one the switch can only be turned off. The provider is undefined while it loads.
 */
export function providerReady(provider: ModelProviderConfig | undefined): boolean {
  return provider !== undefined && keyStored(provider)
}
