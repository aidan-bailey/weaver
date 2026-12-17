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

/** Each switch the API refused, with why: a switch's entry stays until that switch is toggled again. */
export type ToggleFailures = Readonly<Record<string, unknown>>

export type ToggleEvent = { kind: 'toggled'; key: string } | { kind: 'refused'; key: string; error: unknown }

/**
 * The failures after a toggle starts (it clears that switch's entry) or the API refuses one (it records why).
 * Keyed by switch, so a refusal of one switch never hides or clears another's.
 */
export function toggleFailures(failures: ToggleFailures, event: ToggleEvent): ToggleFailures {
  if (event.kind === 'refused') return { ...failures, [event.key]: event.error }
  if (!Object.hasOwn(failures, event.key)) return failures
  return Object.fromEntries(Object.entries(failures).filter(([key]) => key !== event.key))
}
